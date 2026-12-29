#!/usr/bin/env bash
# skills/control-plane/test.sh — CDT-658 T3/T8 suite for the setup driver.
#
# Hermetic end-to-end (SPEC-043 Test): fakes for `docker`, `systemctl`,
# `loginctl`, `uname`, `curl`, and BOTH service CLIs (the driver calls them by
# their control-plane/dist/ path, so the build fake plants an executable fake
# in dist/ and the real dist-path call is exercised — AC11). Scratch $HOME and
# TMPDIR via tests/lib/hermetic.sh. No network, no real container, no systemd,
# no LLM. bash + coreutils only; no bash-4/GNU-only constructs (SPEC-021 C1-C7).
#
# Coverage: M1 dispatch, M6 table + footer, M7/AC12 exit-code matrix, M11/M12
# probe flow with the T0 rulings (start only, journal-state branch, hygiene)
# and the M11 runner override, AC1/AC2/AC3 (one unit + reset-failed), AC6
# read-only runner, AC7 WSL2 rows, AC8/AC9 fail-closed, AC10 linger, AC11 dist
# path, AC13 hygiene, the CDT-670 chiefd currency row (PASS / FAIL with the
# restart command / WARN on an unreadable read, AC3) and the CDT-678 AC2
# served-version display on it (the /v1/version read, the dev/unstamped name,
# the unreadable read as the CDT-831 AC5 FAIL), the M5 ExecStart target
# run for real by the fake manager, the record-status single home, and the
# SPEC-044 CDT-829/CDT-831 upgrade path: the ride set, the ride bound, the
# unreadable rider, the schema-safe binary + journal rollback, and the rollback
# proof (is-active + GET /v1/version) — on a test unit and fixtures only, never
# the live dev-team-chiefd unit and never the live run.db — and the
# SPEC-064 CDT-905 phone channel: the off default, --phone-sid / --phone-off /
# --uninstall, the atomic key-preserving write, the env resolution order, the
# flag refusals (exit 64), --status's zero write, and the
# controlplane.chiefd.phone row in its configured / off / broken states.
#
# Run: bash skills/control-plane/test.sh   (exit 0 clean, 1 on any FAIL)
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
PLUGIN_ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
SETUP="$HERE/setup.sh"
RECORD="$PLUGIN_ROOT/skills/lib/record-status.sh"
APPROVED='docker.io/library/golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea'
PROBE_ID='devteam-setup-probe'

# The AC4 cases need a non-elevated shell of our own.
if env | grep -q '^SUDO_'; then
  echo "SKIP: this suite runs under sudo — the AC4 guard cases need a clean env"
  exit 77
fi

# shellcheck source=../../tests/lib/hermetic.sh
. "$PLUGIN_ROOT/tests/lib/hermetic.sh"
# shellcheck source=../../tests/lib/mtimes.sh
. "$PLUGIN_ROOT/tests/lib/mtimes.sh"
hermetic_init

PASS=0
FAIL=0
# CDT-620 T2 (CDT-646 pattern, as skills/council/test-tier-grade.sh does it):
# collect the failing check labels and print them as a block at the end, so
# every failing name lands inside the runner's 20-line failure tail (the
# inline FAIL lines scroll far above it). Additive: checks, order and counters
# only grow (141 → 144 with the three CDT-620 BSD-date regression bites).
FAILED_LABELS=""
record_fail() { FAILED_LABELS="$FAILED_LABELS$1\n"; }
ok() { PASS=$((PASS + 1)); printf 'PASS: %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL: %s\n' "$1" >&2; record_fail "$1"; }

OUT=''
RC=0

has() { # has <needle> — OUT contains it
  case "$OUT" in
    *"$1"*) return 0 ;;
  esac
  return 1
}

count_lines() { # count_lines <regex> <file>
  local n
  n=$(grep -c -e "$1" "$2" 2>/dev/null || true)
  printf '%s\n' "${n:-0}"
}

mode_of() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1" 2>/dev/null; }

mtime_of() { stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null; }

# ---- fixtures ----------------------------------------------------------------

SCRATCH=$(mktemp -d "$TMPDIR/cp-setup.XXXXXX")
FAKE_BIN="$SCRATCH/fakebin"
SVC_FAKE="$SCRATCH/svcfake"
STATE="$SCRATCH/state"
CHECKOUT="$SCRATCH/checkout"
mkdir -p "$FAKE_BIN" "$SVC_FAKE" "$STATE" \
  "$CHECKOUT/control-plane/cmd/node-agent" "$CHECKOUT/control-plane/cmd/chiefd" \
  "$CHECKOUT/control-plane/cmd/journalctl" "$CHECKOUT/.claude/runs/agent"

printf 'module github.com/cold-dark-void/claude-dev-team/control-plane\n' >"$CHECKOUT/control-plane/go.mod"
printf "IMAGE='%s'\n" "$APPROVED" >"$CHECKOUT/control-plane/build.sh"

# The journal the plugin must never touch (SPEC-043 M9; ADR 0001).
JOURNAL="$CHECKOUT/.claude/runs/run.db"
printf 'journal row: devteam-setup-probe run_started\njournal row: devteam-setup-probe run_completed\n' >"$JOURNAL"
cp -- "$JOURNAL" "$SCRATCH/journal.copy"

DOCKER_LOG="$STATE/docker.log"
SYSTEMCTL_LOG="$STATE/systemctl.log"
JOURNAL_LOG="$STATE/journalctl.log"
AGENT_LOG="$STATE/agent.log"
CURL_LOG="$STATE/curl.log"
LOGINCTL_LOG="$STATE/loginctl.log"
JOURNAL_STATE="$STATE/journal-state"
RIDE_EVENTS="$STATE/ride-events"
STOP_FLAG="$STATE/stop-called"
EXEC_LOG="$STATE/execstart.log"
DB_CREATE_LOG="$STATE/journal-db-created.log"
MIGRATE_LOG="$STATE/schema-migration.log"
NODE_JSON="$CHECKOUT/.claude/dev-team/node.json"
# The SPEC-064 CDT-905 phone channel's setting, beside node.json in the same
# git-ignored project config directory.
PHONE_CFG="$CHECKOUT/.claude/dev-team/config.json"
: >"$DOCKER_LOG"; : >"$SYSTEMCTL_LOG"; : >"$JOURNAL_LOG"
: >"$AGENT_LOG"; : >"$CURL_LOG"; : >"$LOGINCTL_LOG"
: >"$EXEC_LOG"; : >"$MIGRATE_LOG"; : >"$DB_CREATE_LOG"; : >"$STOP_FLAG"
printf 'norows\n' >"$JOURNAL_STATE"

# ---- the service-CLI fakes (planted into control-plane/dist by the build) ----

cat >"$SVC_FAKE/journalctl" <<'FAKE'
#!/usr/bin/env bash
# fake control-plane/dist/journalctl — argv is logged with $0 so the suite can
# prove the driver called it by its dist path (SPEC-043 AC11).
printf '%s %s\n' "$0" "$*" >>"${CP_FAKE_JOURNAL_LOG:-/dev/null}"
# `journalctl list` (SPEC-044 CDT-889 AC3): the run set the journal carries, one
# NDJSON row per run. The set is derived from the per-run state fixtures — the
# same rows `read --state` answers from — so a fixture that puts a run on the
# journal names it in the enumeration too. CP_FAKE_LIST_FILE overrides it with
# the exact rows; CP_FAKE_LIST_BREAK_FILE / CP_FAKE_LIST_ERR answer the read that
# fails, which the ride check must name and never read as an empty set.
if [ "${1:-}" = "list" ]; then
  if [ "${CP_FAKE_LIST_ERR:-0}" = "1" ] ||
    { [ -n "${CP_FAKE_LIST_BREAK_FILE:-}" ] && [ -f "${CP_FAKE_LIST_BREAK_FILE}" ]; }; then
    printf 'journalctl list: unable to open database file: disk full\n' >&2
    exit 1
  fi
  if [ -n "${CP_FAKE_LIST_FILE:-}" ] && [ -f "${CP_FAKE_LIST_FILE}" ]; then
    cat "$CP_FAKE_LIST_FILE"
    exit 0
  fi
  lbase="${CP_FAKE_STATE_FILE:-}"
  [ -n "$lbase" ] || exit 0
  for lf in "$lbase".*; do
    [ -f "$lf" ] || continue
    lrid="${lf##"$lbase"}"
    lrid="${lrid#.}"
    [ -n "$lrid" ] || continue
    lst=$(head -n 1 "$lf" 2>/dev/null)
    lstatus=$(printf '%s' "$lst" | sed -n 's/.*"status":"\([^"]*\)".*/\1/p')
    [ -n "$lstatus" ] || continue
    # journal.State.Name() (control-plane/journal/state.go): the CLI names a
    # halted run `halted:<halt.reason>` — the reason is a field of the nested
    # `halt` object, never part of the status field — so the fixture's
    # enumeration carries the name the real `list` prints.
    if [ "$lstatus" = "halted" ]; then
      lreason=$(printf '%s' "$lst" |
        sed -nE -e 's/.*"halt":\[{][^}]*"reason":"([^"]*)".*/\1/p')
      [ -n "$lreason" ] || lreason='no reason named'
      lstatus="halted:$lreason"
    fi
    printf '{"run_id":"%s","state":"%s"}\n' "$lrid" "$lstatus"
  done
  exit 0
fi
if [ "${1:-}" != "read" ]; then
  printf 'fake journalctl: unknown verb\n' >&2
  exit 64
fi
if [ "${CP_FAKE_JOURNAL_ERR:-0}" = "1" ] ||
  { [ -n "${CP_FAKE_JOURNAL_BREAK_FILE:-}" ] && [ -f "${CP_FAKE_JOURNAL_BREAK_FILE}" ]; }; then
  printf 'journalctl read: unable to open database file: disk full\n' >&2
  exit 1
fi
# The real CLI opens the database it is asked to read, and journal.OpenPath
# creates it (MkdirAll + schema) when it is absent. The fake models that, so a
# driver that skips the read is provably the reason no database appears
# (SPEC-043 M1: --status writes nothing on a fresh node).
shift
fdb=''
rid=''
fevents=0
while [ $# -gt 0 ]; do
  case "$1" in
    --db)
      fdb="${2:-}"
      shift 2 2>/dev/null || shift $#
      ;;
    --run-id)
      rid="${2:-}"
      shift 2 2>/dev/null || shift $#
      ;;
    --events)
      fevents=1
      shift ;;
    *) shift ;;
  esac
done
if [ -n "$fdb" ] && [ ! -f "$fdb" ]; then
  mkdir -p "$(dirname -- "$fdb")"
  : >"$fdb"
  printf 'created %s\n' "$fdb" >>"${CP_FAKE_DB_CREATE_LOG:-/dev/null}"
fi
# `--events` answers the run's rows as NDJSON from the per-run events fixture.
# A restart lands the planted after-rows (the fake systemctl's doing), which is
# how the CDT-829 AC3 cases show the new chiefd's rows appearing after the
# driver took its baseline.
if [ "$fevents" = "1" ]; then
  ef="${CP_FAKE_EVENTS_FILE:-}.${rid}"
  if [ -s "$ef" ]; then
    cat "$ef"
    exit 0
  fi
  printf 'journalctl read: no events for run "%s"\n' "$rid" >&2
  exit 1
fi
st=''
if [ -f "${CP_FAKE_STATE_FILE:-}" ]; then
  st=$(head -n 1 "$CP_FAKE_STATE_FILE" 2>/dev/null)
fi
# A per-run answer overrides the shared one (SPEC-044 CDT-829: the upgrade-ride
# cases read a second run's state next to the probe's).
if [ -n "$rid" ] && [ -f "${CP_FAKE_STATE_FILE:-}.${rid}" ]; then
  st=$(head -n 1 "${CP_FAKE_STATE_FILE}.${rid}" 2>/dev/null)
fi
if [ -z "$st" ] || [ "$st" = "norows" ]; then
  printf 'journalctl read: no events for run "devteam-setup-probe" in %s\n' "${DEVTEAM_RUN_DB:-run.db}" >&2
  exit 1
fi
printf '%s\n' "$st"
exit 0
FAKE

cat >"$SVC_FAKE/node-agent" <<'FAKE'
#!/usr/bin/env bash
# fake control-plane/dist/node-agent — the T0 behaviours:
#   start on a run with no rows spawns, journals completed, removes the pidfile
#   start on a terminal run REFUSES (exit 1, "run is terminal") — spec § Q1a
#   stop is a suite failure: the probe flow must never call it — spec § Q1b
# The log line carries $DEVTEAM_RUNNER so the suite can prove the M11
# per-invocation override lands on the child.
printf '%s %s [DEVTEAM_RUNNER=%s]\n' "$0" "$*" "${DEVTEAM_RUNNER:-}" >>"${CP_FAKE_AGENT_LOG:-/dev/null}"
verb="${1:-}"
shift 2>/dev/null || true
runid=''
cmd=''
while [ $# -gt 0 ]; do
  case "$1" in
    --run-id) runid=${2:-}; shift 2 ;;
    --command) cmd=${2:-}; shift 2 ;;
    --db) shift 2 ;;
    *) shift ;;
  esac
done
pf="${DEVTEAM_MROOT:-.}/.claude/runs/agent/${runid:-unknown}.pid"
st=''
if [ -f "${CP_FAKE_STATE_FILE:-}" ]; then
  st=$(head -n 1 "$CP_FAKE_STATE_FILE" 2>/dev/null)
fi
case "$verb" in
  start)
    case "${CP_FAKE_NA_START_FAIL:-}" in
      lease)
        printf 'node-agent start: journal: lease held by another owner: host:4242 (token 1, heartbeat 2026-11-19T17:00:00Z, limit 108s)\n' >&2
        exit 1 ;;
      terminal)
        printf 'node-agent start: journal: run is terminal: run %s is completed\n' "$runid" >&2
        exit 1 ;;
      boom)
        printf 'agent: spawn %s: executable file not found in $PATH\n' "$cmd" >&2
        exit 1 ;;
    esac
    case "$st" in
      *'"terminal":true'*)
        printf 'node-agent start: journal: run is terminal: run %s is completed\n' "$runid" >&2
        exit 1 ;;
    esac
    mkdir -p "$(dirname -- "$pf")"
    printf '%s\n' "$$" >"$pf"
    case "${CP_FAKE_NA_PIDFILE:-none}" in
      live) printf '%s\n' "${CP_FAKE_NA_PIDFILE_PID:-1}" >"$pf" ;;
      dead) printf '%s\n' "${CP_FAKE_NA_PIDFILE_PID:-1}" >"$pf" ;;
      *) rm -f -- "$pf" ;;
    esac
    printf '{"run_id":"%s","status":"completed","terminal":true,"stall_limit_s":108,"last_heartbeat_ts":"2026-11-19T17:00:00Z"}\n' "$runid" >"$CP_FAKE_STATE_FILE"
    printf 'ok\n'
    exit 0 ;;
  stop)
    printf 'STOP-CALLED\n' >>"${CP_FAKE_STOP_FLAG:-/dev/null}"
    printf 'agent: run has no live runner process: %s is completed\n' "$runid" >&2
    exit 1 ;;
  status)
    printf '{"run_id":"%s","state":"completed"}\n' "$runid"
    exit 0 ;;
  status-node)
    printf '{"runner":"native","source":"none"}\n'
    exit 0 ;;
esac
printf 'fake node-agent: unknown verb\n' >&2
exit 64
FAKE

chmod 755 "$SVC_FAKE/journalctl" "$SVC_FAKE/node-agent"

# ---- the host-command fakes -------------------------------------------------

cat >"$FAKE_BIN/docker" <<'FAKE'
#!/usr/bin/env bash
# fake docker — logs argv; emulates `go build -o <rel> ./cmd/<pkg>` on the
# mount, planting the service fakes so the dist-path calls are real, and
# answers `docker ps` from the env.
printf '%s\n' "$*" >>"${CP_FAKE_DOCKER_LOG:-/dev/null}"
if [ "${1:-}" = "ps" ]; then
  if [ "${CP_FAKE_DOCKER_PS_FAIL:-0}" = "1" ]; then
    printf 'fake docker: cannot connect to the daemon\n' >&2
    exit 1
  fi
  printf '%s\n' "${CP_FAKE_DOCKER_PS:-}" | sed '/^$/d'
  exit 0
fi
# CP_FAKE_DOCKER_FAIL is a compile failure: `docker info` stays healthy, so the
# case lands in the build phase, not in preflight.
if [ "${CP_FAKE_DOCKER_FAIL:-0}" = "1" ] && [ "${1:-}" = "run" ]; then
  printf 'fake docker: compile error\n' >&2
  exit 1
fi
[ "${1:-}" = "run" ] || exit 0
mnt='' out='' pkg=''
prev=''
for a in "$@"; do
  case "$prev" in
    -v) mnt=${a%%:/src} ;;
    -o) out=$a ;;
  esac
  case "$a" in
    ./cmd/*) pkg=${a#./cmd/} ;;
  esac
  prev=$a
done
[ -n "$mnt" ] && [ -n "$out" ] && [ -n "$pkg" ] || exit 0
f="$mnt/control-plane/$out"
mkdir -p "$(dirname -- "$f")"
case "$pkg" in
  node-agent | journalctl) cp -- "$CP_FAKE_SVC_DIR/$pkg" "$f" ;;
  chiefd)
    if [ "${CP_FAKE_EXECUTABLE:-0}" = "1" ]; then
      # An executable chiefd: the ExecStart case runs the installed binary the
      # way systemd does, so it must be a real program that reports its argv.
      cat >"$f" <<'STUB'
#!/usr/bin/env bash
printf '%s %s\n' "$0" "$*" >>"${CP_FAKE_EXEC_LOG:-/dev/null}"
exit "${CP_FAKE_EXEC_RC:-0}"
STUB
    else
      printf 'fake-binary %s\n' chiefd >"$f"
    fi
    chmod 755 "$f"
    exit 0 ;;
  *) printf 'fake-binary %s\n' "$pkg" >"$f" ;;
esac
chmod 755 "$f"
exit 0
FAKE

cat >"$FAKE_BIN/systemctl" <<'FAKE'
#!/usr/bin/env bash
# fake systemctl — logs argv; answers the state verbs from env.
printf '%s\n' "$*" >>"${CP_FAKE_SYSTEMCTL_LOG:-/dev/null}"
shift 1 2>/dev/null || true
verb="${1:-}"
unit=''
for a in "$@"; do
  case "$a" in
    *.service | *.scope) unit="$a" ;;
  esac
done
state="${CP_FAKE_SYSTEM_STATE:-running}"
# CP_FAKE_SHIM_SCOPES_GONE support: systemd frees a transient scope it has
# stopped, so the unit disappears from the unit file after the restart that
# stopped it.
_scope_freed() { # _scope_freed <unit> — rc 0 when systemd has freed this unit
  local _g _n _after
  [ -n "${CP_FAKE_SHIM_SCOPES_GONE:-}" ] || return 1
  _after="${CP_FAKE_SHIM_SCOPES_GONE_AFTER:-1}"
  for _g in $CP_FAKE_SHIM_SCOPES_GONE; do
    [ "$_g" = "$1" ] || continue
    _n=$(cat "${CP_FAKE_RESTART_COUNT_FILE:-/nonexistent}" 2>/dev/null || printf '0')
    case "$_n" in
      '' | *[!0-9]*) _n=0 ;;
    esac
    [ "$_n" -ge "$_after" ] && return 0
    return 1
  done
  return 1
}
# The SPEC-044 CDT-840 AC4 fixture hook:
#   CP_FAKE_SHIM_SCOPES='<unit>=<active state> …' — the shim scopes this node's
#     shims created for a run, with the state systemd answers for each.
#     `list-units dev-team-shim-<run>-*` answers the matching unit as systemd 262
#     answers it — the FULL row (`<unit> loaded <state> <sub> [systemd-run]
#     <path> serve`), since `list-units` ignores `-p UNIT --value` — and
#     `is-active <unit>` answers its state, which is how the ride row proves it
#     reads the unit NAME out of the row and names the scope unit it found ended
#     (an inactive/failed scope is ended), never a state or description token of
#     the row (SPEC-044 CDT-880 AC1).
#   CP_FAKE_SHIM_SCOPES_GONE='<unit> …' — the transient scopes systemd FREES from
#     restart number $CP_FAKE_SHIM_SCOPES_GONE_AFTER (default 1): `list-units`
#     answers them until that restart lands (the pre-restart snapshot sees them)
#     and answers nothing for them after it, with `is-active` answering
#     `inactive`. systemd frees a stopped transient scope, so a ride check can
#     only name one from its own snapshot (SPEC-044 CDT-840 AC4). An upgrade case
#     starts the unit on its first install, so the upgrade restart is number 2:
#     the snapshot runs before it, the ride row after it.
# The SPEC-044 CDT-840 AC2 fixture counts restarts, so the fake curl can answer
# as the binary that is running: the replay refusal starts at restart number
# $CP_FAKE_REPLAY_AFTER_RESTARTS (the restore's restart is the second one, after
# the upgrade restart — the row is one the restored binary predates).
if [ "$verb" = "restart" ] && [ -n "${CP_FAKE_RESTART_COUNT_FILE:-}" ]; then
  _n=$(cat "$CP_FAKE_RESTART_COUNT_FILE" 2>/dev/null || printf '0')
  case "$_n" in
    '' | *[!0-9]*) _n=0 ;;
  esac
  printf '%s\n' "$((_n + 1))" >"$CP_FAKE_RESTART_COUNT_FILE" || exit 1
fi
# The SPEC-044 CDT-831 fixture hooks, both fired by a chiefd restart:
#   CP_FAKE_DB_SCHEMA_MIGRATE=1 — the new chiefd rewrites the run journal into
#     its new schema (the 2026-12-14 incident shape: the journal the previous
#     chiefd wrote is gone the moment the new one opens it).
#   CP_FAKE_JOURNAL_BREAK_ON_RESTART=1 — every journal read after the restart
#     fails, which is how a ride verdict reads as `unreadable`.
# The SPEC-044 CDT-832 fixture hooks, also fired by a restart, on a journal that
# is a real sqlite database (the shape the row-safe rollback reasons about):
#   CP_FAKE_DB_ROWS_ON_RESTART=<n> — the new chiefd writes <n> takeover rows.
#   CP_FAKE_DB_SCHEMA_BUMP=<v> — the new chiefd raises journal_meta
#     schema_version to <v>, the journal shape the saved binary cannot open.
#   CP_FAKE_DB_STOP_BREAK=1 — on the STOP verb, the journal becomes unreadable,
#     which is how the rollback's copy-at-the-stop-moment refusal is exercised.
if [ "$verb" = "stop" ] && [ "${CP_FAKE_DB_STOP_BREAK:-0}" = "1" ] &&
  [ -n "${DEVTEAM_RUN_DB:-}" ]; then
  chmod 000 -- "$DEVTEAM_RUN_DB" 2>/dev/null || true
fi
if [ "$verb" = "restart" ] && [ "${CP_FAKE_DB_SCHEMA_MIGRATE:-0}" = "1" ]; then
  _db="${DEVTEAM_RUN_DB:-${DEVTEAM_MROOT:-.}/.claude/runs/run.db}"
  _mig="${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}.migrated"
  if [ -f "$_db" ] && [ ! -f "$_mig" ]; then
    printf 'schema 2: journal rows rewritten by the new chiefd\n' >>"$_db"
    printf 'migrated %s\n' "$_db" >>"${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}"
    : >"$_mig"
  fi
fi
# The SPEC-044 CDT-832 fixture hooks, both fired by the upgrade restart on a
# journal that is a real sqlite database:
#   CP_FAKE_DB_ROWS_ON_RESTART=<n> — the new chiefd appends <n> rows (the rows
#     a rollback must carry, AC3/AC4).
#   CP_FAKE_DB_SCHEMA_BUMP=<v> — the new chiefd restamps journal_meta
#     schema_version to <v> and rebuilds the events table with one extra column
#     (the journal shape the saved binary cannot open).
#   CP_FAKE_DB_SCHEMA_ONLY=<v> — the restamp alone, no table rebuild, no rows.
if [ "$verb" = "restart" ] && [ -n "${CP_FAKE_DB_SCHEMA_ONLY:-}" ] &&
  [ -f "${DEVTEAM_RUN_DB:-}" ]; then
  _so="${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}.restamped"
  if [ ! -f "$_so" ]; then
    sqlite3 "$DEVTEAM_RUN_DB" \
      "update journal_meta set value = '${CP_FAKE_DB_SCHEMA_ONLY}' where key = 'schema_version'" || exit 1
    printf 'restamped %s\n' "$CP_FAKE_DB_SCHEMA_ONLY" >>"${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}"
    : >"$_so"
  fi
fi
if [ "$verb" = "restart" ] &&
  { [ -n "${CP_FAKE_DB_ROWS_ON_RESTART:-}" ] || [ -n "${CP_FAKE_DB_SCHEMA_BUMP:-}" ]; }; then
  _db="${DEVTEAM_RUN_DB:-${DEVTEAM_MROOT:-.}/.claude/runs/run.db}"
  _row="${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}.rows"
  if [ -f "$_db" ] && [ ! -f "$_row" ]; then
    if [ -n "${CP_FAKE_DB_SCHEMA_BUMP:-}" ]; then
      sqlite3 "$_db" \
        "update journal_meta set value = '${CP_FAKE_DB_SCHEMA_BUMP}' where key = 'schema_version';
         create table events_new (seq integer primary key autoincrement, ts text not null,
           run_id text not null, kind text not null, payload_json text not null default '{}',
           idempotency_key text, card_path text, card_ts text, card_run_id text, migration_note text);
         insert into events_new (seq, ts, run_id, kind, payload_json, idempotency_key, card_path, card_ts, card_run_id)
           select seq, ts, run_id, kind, payload_json, idempotency_key, card_path, card_ts, card_run_id from events;
         drop table events;
         alter table events_new rename to events;" || exit 1
    fi
    _n="${CP_FAKE_DB_ROWS_ON_RESTART:-0}"
    _i=1
    while [ "$_i" -le "$_n" ]; do
      sqlite3 "$_db" \
        "insert into events (ts, run_id, kind) values ('2026-12-14T09:30:00Z', 'CDT-832-run', 'run_progress');" ||
        exit 1
      _i=$((_i + 1))
    done
    printf 'wrote %s rows, schema %s\n' "$_n" "${CP_FAKE_DB_SCHEMA_BUMP:-kept}" \
      >>"${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}"
    : >"$_row"
  fi
fi
#   CP_FAKE_DB_DUP_KEY_ON_RESTART=<key> — the new chiefd writes one row whose
#     idempotency_key is <key>, the key the pre-open copy already carries, so the
#     row move meets the unique index idx_events_idem.
if [ "$verb" = "restart" ] && [ -n "${CP_FAKE_DB_DUP_KEY_ON_RESTART:-}" ] &&
  [ -f "${DEVTEAM_RUN_DB:-}" ]; then
  _dup="${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}.dupkey"
  if [ ! -f "$_dup" ]; then
    sqlite3 "$DEVTEAM_RUN_DB" \
      "insert into events (ts, run_id, kind, idempotency_key) values
        ('2026-12-14T09:30:00Z', 'CDT-832-run', 'run_progress',
         '${CP_FAKE_DB_DUP_KEY_ON_RESTART}')" || exit 1
    printf 'wrote a row on key %s\n' "$CP_FAKE_DB_DUP_KEY_ON_RESTART" \
      >>"${CP_FAKE_DB_MIGRATE_LOG:-/dev/null}"
    : >"$_dup"
  fi
fi
if [ "$verb" = "restart" ] && [ "${CP_FAKE_JOURNAL_BREAK_ON_RESTART:-0}" = "1" ] &&
  [ -n "${CP_FAKE_JOURNAL_BREAK_FILE:-}" ]; then
  printf 'broken\n' >"$CP_FAKE_JOURNAL_BREAK_FILE" || exit 1
fi
# CDT-829 AC3: a chiefd restart lands the rows the new chiefd writes — one
# riding run's takeover road, planted by the case as `<events>.<run>.after`.
# The driver took its journal baseline before this restart, so these are exactly
# the rows the AC3 discriminator reads.
if [ "$verb" = "restart" ] && [ -n "${CP_FAKE_EVENTS_FILE:-}" ]; then
  for _ev in "$CP_FAKE_EVENTS_FILE".*.after; do
    [ -f "$_ev" ] || continue
    _rid=${_ev#"$CP_FAKE_EVENTS_FILE".}
    cat "$_ev" >>"${CP_FAKE_EVENTS_FILE}.${_rid%.after}" || exit 1
  done
fi
# SPEC-044 CDT-889 AC3: a chiefd restart also lands the state the new chiefd's
# takeover wrote for a riding run — planted as `<state>.<run>.after`. The driver
# read `running` at the snapshot, and the ride window reads what the restart
# left behind, which is how a run that halted inside the window is named.
if [ "$verb" = "restart" ] && [ -n "${CP_FAKE_STATE_FILE:-}" ]; then
  for _stt in "$CP_FAKE_STATE_FILE".*.after; do
    [ -f "$_stt" ] || continue
    _stt_rid=${_stt#"$CP_FAKE_STATE_FILE".}
    cat "$_stt" >"${CP_FAKE_STATE_FILE}.${_stt_rid%.after}" || exit 1
  done
fi
case "$verb" in
  is-system-running)
    printf '%s\n' "$state"
    if [ "$state" = "degraded" ]; then exit 1; fi
    exit 0 ;;
  list-units)
    # systemd 262 ignores `-p UNIT --value` on `list-units` and prints the whole
    # row (`<unit> loaded active running [systemd-run] <path> serve`), so this is
    # the answer shape the ride check must read a unit name out of — the first
    # field, never a word-split row (SPEC-044 CDT-880 AC1).
    _pat=''
    for _a in "$@"; do
      case "$_a" in dev-team-shim-*) _pat="$_a" ;; esac
    done
    for _s in ${CP_FAKE_SHIM_SCOPES:-}; do
      _u=${_s%%=*}
      _scope_freed "$_u" && continue
      case "$_u" in
        $_pat)
          _st=${_s#*=}
          _sub='dead'
          case "$_st" in
            active | reloading) _sub='running' ;;
            activating) _sub='start' ;;
            failed) _sub='failed' ;;
          esac
          printf '%s loaded %s %s [systemd-run] /usr/local/bin/chief-shim serve\n' \
            "$_u" "$_st" "$_sub"
          ;;
      esac
    done
    exit 0 ;;
  is-active)
    # systemd answers about the NAME it was given: a name it has no unit for is
    # `inactive`, exit 3 — a state, description, or path token of a `list-units`
    # row is exactly such a name (SPEC-044 CDT-880 AC1). The name is the last
    # non-flag argument, not the `.service`/`.scope` scan alone.
    _asked=''
    for _a in "$@"; do
      case "$_a" in
        -*) ;;
        *) _asked="$_a" ;;
      esac
    done
    [ -z "$_asked" ] || unit="$_asked"
    if _scope_freed "$unit"; then
      printf 'inactive\n'
      exit 3
    fi
    for _s in ${CP_FAKE_SHIM_SCOPES:-}; do
      case "$unit" in
        "${_s%%=*}")
          printf '%s\n' "${_s#*=}"
          case "${_s#*=}" in
            active | activating) exit 0 ;;
          esac
          exit 3 ;;
      esac
    done
    case "$unit" in
      *.service | *.scope | *.socket | *.target | *.mount | *.swap | *.timer | \
      *.path | *.slice | *.device) ;;
      *)
        printf 'inactive\n'
        exit 3 ;;
    esac
    printf '%s\n' "${CP_FAKE_UNIT_ACTIVE:-active}"
    if [ "${CP_FAKE_UNIT_ACTIVE:-active}" = "active" ]; then exit 0; fi
    exit 3 ;;
  is-enabled)
    printf '%s\n' "${CP_FAKE_UNIT_ENABLED:-enabled}"
    if [ "${CP_FAKE_UNIT_ENABLED:-enabled}" = "enabled" ]; then exit 0; fi
    exit 1 ;;
  show)
    case " $* " in
      *ExecMainStartTimestamp*)
        # `-p ExecMainStartTimestamp --value` answers systemd's wall-clock shape
        # ("Thu 2026-11-26 13:00:58 EST"). CP_FAKE_START_TS picks the answer:
        # 'now', an epoch offset in seconds, 'empty' (no value), 'garbage'
        # (an unparseable value), or 'none' (the show call itself fails) — the
        # CDT-670 AC3 currency readings.
        _off="${CP_FAKE_START_TS-now}"
        case "$_off" in
          empty) printf '\n'; exit 0 ;;
          garbage) printf 'n/a\n'; exit 0 ;;
          none) exit 1 ;;
          now) _off=0 ;;
        esac
        _at=$(( $(date +%s) + _off ))
        LC_ALL=C date -u -d "@$_at" '+%a %Y-%m-%d %H:%M:%S UTC' 2>/dev/null \
          || LC_ALL=C date -u -r "$_at" '+%a %Y-%m-%d %H:%M:%S UTC'
        exit 0 ;;
    esac
    # `-p Environment` answers the manager's merged view: the unit file plus the
    # operator drop-ins, in load order, with the systemd quotes stripped
    # (CDT-666). CP_FAKE_SHOW_EMPTY models the pre-CDT-666 unstamped unit.
    ufile="${CP_FAKE_UNIT_DIR:-$HOME/.config/systemd/user}/${unit:-}"
    vals=$(sed -n 's/^Environment=//p' "$ufile" 2>/dev/null | tr -d '"' | tr '\n' ' ')
    for d in "$ufile.d"/*.conf; do
      [ -f "$d" ] || continue
      vals="$vals $(sed -n 's/^Environment=//p' "$d" | tr -d '"' | tr '\n' ' ')"
    done
    if [ "${CP_FAKE_SHOW_EMPTY:-0}" = "1" ]; then vals=''; fi
    # systemd answers one merged line, values space-separated.
    printf 'Environment=%s\n' "$(printf '%s' "$vals" | tr -s '[:space:]' ' ' | sed -e 's/^ //' -e 's/ $//')"
    exit 0 ;;
esac
if [ "${CP_FAKE_SYSTEMCTL_FAIL:-0}" = "1" ]; then exit 1; fi
if { [ "$verb" = "enable" ] || [ "$verb" = "start" ]; } &&
  [ "${CP_FAKE_SYSTEMCTL_EXEC:-0}" = "1" ] && [ -n "$unit" ]; then
  # Run the unit the way the manager does: read ExecStart, expand %h, exec it,
  # answer with its exit code (SPEC-043 M5, the T7 real-node shape).
  uf="${CP_FAKE_UNIT_DIR:-$HOME/.config/systemd/user}/$unit"
  line=$(sed -n 's/^ExecStart=//p' "$uf" 2>/dev/null | head -n 1)
  if [ -z "$line" ]; then
    printf 'fake systemctl: no ExecStart in %s\n' "$uf" >&2
    exit 1
  fi
  line=${line//%h/$HOME}
  # The scratch unit paths this suite writes carry no spaces, so the split is
  # the argv systemd passes.
  set -- $line
  "$@"
  rc=$?
  printf 'execstart %s rc=%s\n' "$unit" "$rc" >>"${CP_FAKE_EXEC_LOG:-/dev/null}"
  exit "$rc"
fi
exit 0
FAKE

cat >"$FAKE_BIN/uname" <<'FAKE'
#!/usr/bin/env bash
# fake uname — inert by default (this host is Linux/x86_64).
case "${1:-}" in
  -m) printf '%s\n' "${CP_FAKE_UNAME_M:-x86_64}" ;;
  -r) printf '%s\n' "${CP_FAKE_UNAME_R:-6.18.58.1-microsoft-standard-WSL2}" ;;
  *) printf '%s\n' "${CP_FAKE_UNAME_S:-Linux}" ;;
esac
FAKE

cat >"$FAKE_BIN/loginctl" <<'FAKE'
#!/usr/bin/env bash
# fake loginctl — `show-user <name> -p Linger` answers one Key=value line
# (the T0 § Q2 shape).
printf '%s\n' "$*" >>"${CP_FAKE_LOGINCTL_LOG:-/dev/null}"
if [ "${CP_FAKE_LOGINCTL_FAIL:-0}" = "1" ]; then
  printf 'FakeUser1000\n' >&2
  exit 1
fi
printf 'Linger=%s\n' "${CP_FAKE_LINGER:-no}"
exit 0
FAKE

cat >"$FAKE_BIN/curl" <<'FAKE'
#!/usr/bin/env bash
# fake curl — logs argv, answers the chiefd API GET from env. The GET body is
# the run board chiefd serves, built from the journal database it opens:
# ${CP_FAKE_CHIEF_DB:-$DEVTEAM_MROOT/.claude/runs/run.db}. Pointing that at
# another file models a chiefd that resolved a different $MROOT, which is how
# the CDT-666 "the served journal is the project's" row is exercised.
# The /v1/version verb answers the identity the running binary carries
# (CDT-678 AC2): CP_FAKE_CHIEF_VERSION + CP_FAKE_CHIEF_COMMIT, with
# CP_FAKE_VERSION_FAIL and CP_FAKE_VERSION_NO_FIELD for the degrade paths.
printf '%s\n' "$*" >>"${CP_FAKE_CURL_LOG:-/dev/null}"
if [ "${CP_FAKE_CURL_FAIL:-0}" = "1" ]; then
  printf 'curl: (7) Failed to connect to 127.0.0.1 port 8090\n' >&2
  exit 7
fi
# The fake curl's transient-failure hook (SPEC-044 CDT-832 AC5):
#   CP_FAKE_VERSION_REFUSE=<n> — the first n GET /v1/version reads refuse the
#     connection (curl exit 7, the connection-refused shape a restarting chiefd
#     answers) and every read after them succeeds. It is how a case proves the
#     served-version read is retried inside the post-restart window.
out=''
wfmt=0
url=''
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="${2:-}"; shift 2 ;;
    -w) wfmt=1; shift 2 ;;
    -m) shift 2 ;;
    -*) shift ;;
    *) url=$1; shift ;;
  esac
done
body='{"runs":[]}'
is_version=0
case "$url" in
  */v1/version)
    is_version=1
    if [ "${CP_FAKE_VERSION_FAIL:-0}" = "1" ]; then
      printf 'curl: (7) Failed to connect to 127.0.0.1 port 8090\n' >&2
      exit 7
    fi
    case "${CP_FAKE_VERSION_REFUSE:-}" in
      '' | *[!0-9]*) : ;;
      *)
        if [ -n "${CP_FAKE_VERSION_REFUSE_FILE:-}" ] &&
          [ -f "$CP_FAKE_VERSION_REFUSE_FILE" ]; then
          _n=$(cat "$CP_FAKE_VERSION_REFUSE_FILE" 2>/dev/null || printf '0')
          case "$_n" in
            '' | *[!0-9]*) _n=0 ;;
          esac
          if [ "$_n" -lt "$CP_FAKE_VERSION_REFUSE" ]; then
            printf '%s\n' "$((_n + 1))" >"$CP_FAKE_VERSION_REFUSE_FILE"
            printf 'curl: (7) Failed to connect to 127.0.0.1 port 8090\n' >&2
            exit 7
          fi
        fi
        ;;
    esac
    if [ "${CP_FAKE_VERSION_NO_FIELD:-0}" != "1" ]; then
      body="{\"version\":\"${CP_FAKE_CHIEF_VERSION:-dev}\",\"commit\":\"${CP_FAKE_CHIEF_COMMIT:-}\"}"
    fi
    ;;
esac
db="${CP_FAKE_CHIEF_DB:-${DEVTEAM_MROOT:-}/.claude/runs/run.db}"
if [ "$is_version" = 0 ] && [ -n "$db" ] && [ -f "$db" ]; then
  runs=''
  while IFS= read -r rid; do
    [ -n "$rid" ] || continue
    runs="${runs:+$runs,}{\"run_id\":\"$rid\"}"
  done <<EOS
$(sed -n 's/^journal row: \([^ ]*\) run_started$/\1/p' "$db" | sort -u)
EOS
  body="{\"runs\":[${runs}]}"
fi
# The SPEC-044 CDT-840 AC2 fixture hook — the restored (older) chiefd's replay
# refusal:
#   CP_FAKE_REPLAY_REFUSES=<effect>[,<effect>…] — the run journal is a real sqlite
#     database and this build cannot replay a `side_effect` row whose effect is in
#     the list. Every run read answers HTTP 500 carrying chiefd's own replay
#     message and the row's seq (`journal: replay seq N (side_effect): …`), which
#     is how the 2026-12-15 rollback lost the run list with the unit active. The
#     answer is read from the journal, so it clears when the row leaves it.
http_rc=0
if [ "$is_version" = 0 ] && [ -n "${CP_FAKE_REPLAY_REFUSES:-}" ] &&
  command -v sqlite3 >/dev/null 2>&1; then
  _rdb="${DEVTEAM_RUN_DB:-$db}"
  _rn=$(cat "${CP_FAKE_RESTART_COUNT_FILE:-/nonexistent}" 2>/dev/null || printf '0')
  case "$_rn" in
    '' | *[!0-9]*) _rn=0 ;;
  esac
  if [ "$_rn" -lt "${CP_FAKE_REPLAY_AFTER_RESTARTS:-1}" ]; then
    _rdb=''
  fi
  _pat=''
  _savedifs=$IFS
  IFS=','
  for _e in $CP_FAKE_REPLAY_REFUSES; do
    [ -n "$_e" ] || continue
    case "$_e" in *\'*) continue ;; esac
    [ -z "$_pat" ] || _pat="$_pat or "
    _pat="${_pat}payload_json like '%\"effect\":\"$_e\"%'"
  done
  IFS=$_savedifs
  if [ -n "$_pat" ] && [ -f "$_rdb" ]; then
    _seq=$(sqlite3 "$_rdb" "select seq from events where kind = 'side_effect' and
      ($_pat) order by seq limit 1" 2>/dev/null)
    if [ -n "$_seq" ]; then
      body="{\"error\":\"journal: replay seq ${_seq} (side_effect): journal: invalid transition: side_effect from halted:operator_halt\"}"
      http_rc=22
    fi
  fi
fi
if [ -n "$out" ] && [ "$out" != '/dev/null' ]; then
  printf '%s\n' "$body" >"$out"
fi
if [ "$out" != '/dev/null' ]; then
  printf '%s\n' "$body"
fi
if [ "$wfmt" = 1 ]; then
  if [ "$http_rc" = 0 ]; then printf '200\n'; else printf '500\n'; fi
fi
if [ "$http_rc" != 0 ]; then
  printf 'curl: (22) The requested URL returned error: 500\n' >&2
  exit "$http_rc"
fi
exit 0
FAKE

chmod 755 "$FAKE_BIN/docker" "$FAKE_BIN/systemctl" "$FAKE_BIN/uname" \
  "$FAKE_BIN/loginctl" "$FAKE_BIN/curl"

PATH="$FAKE_BIN:$PATH"
export PATH CP_FAKE_SVC_DIR="$SVC_FAKE"

# Safety: every host command the driver can reach is a fake, so no case can
# build a real container, touch a real unit, or hide WSL2.
for _f in docker systemctl uname loginctl curl; do
  if [ "$(command -v "$_f")" != "$FAKE_BIN/$_f" ]; then
    printf 'SETUP FAIL: %s does not resolve to the fake (%s)\n' "$_f" "$(command -v "$_f" 2>/dev/null || echo none)" >&2
    exit 1
  fi
done

# A PATH with jq hidden: the journal-state parser falls back to awk (SPEC-043
# M12 branch), so the fallback needs its own coverage.
NO_JQ="$SCRATCH/nojq"
mkdir -p "$NO_JQ"
for _t in awk basename bash cat chmod cmp cp cut date dirname env grep head id \
  ln mkdir mv mktemp rm sed sleep stat touch tr uname wc; do
  _p=$(command -v "$_t" 2>/dev/null || true)
  [ -n "$_p" ] && ln -s "$_p" "$NO_JQ/$_t"
done
for _f in docker systemctl uname loginctl curl; do
  ln -s "$FAKE_BIN/$_f" "$NO_JQ/$_f"
done

BIN_DIR="$HOME/.local/bin"
UNIT_DIR="$HOME/.config/systemd/user"
UL="$UNIT_DIR/dev-team-node-agent.service"  # the pre-T8 unit SPEC-043 M5 drops
UC="$UNIT_DIR/dev-team-chiefd.service"
BA="$BIN_DIR/node-agent"
BC="$BIN_DIR/chiefd"
BS="$BIN_DIR/chief-shim"
PIDFILE="$CHECKOUT/.claude/runs/agent/$PROBE_ID.pid"
WSLCONF="$SCRATCH/wsl.conf"

# A live process for the AC13 hygiene FAIL fixture.
sleep 300 >/dev/null 2>&1 &
LIVED=$!

reset_state() { # fresh install targets, fresh logs, WSL2-with-systemd node
  rm -rf "$HOME/.local" "$HOME/.config" "$CHECKOUT/control-plane/dist"
  rm -f -- "$PIDFILE"
  mkdir -p "$CHECKOUT/.claude/runs/agent"
  printf 'journal row: devteam-setup-probe run_started\njournal row: devteam-setup-probe run_completed\n' >"$JOURNAL"
  cp -- "$JOURNAL" "$SCRATCH/journal.copy"
  : >"$DOCKER_LOG"; : >"$SYSTEMCTL_LOG"; : >"$JOURNAL_LOG"
  : >"$AGENT_LOG"; : >"$CURL_LOG"; : >"$LOGINCTL_LOG"; : >"$STOP_FLAG"
  : >"$DB_CREATE_LOG"
  rm -f -- "$JOURNAL_STATE".*
  rm -f -- "$RIDE_EVENTS" "$RIDE_EVENTS".*
  # The CDT-840 AC2 sidecar lives beside the sqlite fixture journal.
  rm -f -- "${SJOURNAL:-$SCRATCH/sqlite-run.db}.replay-refused.ndjson"
  rm -rf -- "$CHECKOUT/.claude/runs/shim"
  # SPEC-064 CDT-905: every case starts on a node with no phone setting (the
  # off default) and no session env, so the row and the writer start clean.
  rm -f -- "$PHONE_CFG"
  unset INTERCOM_SID CLAUDE_SESSION_ID
  printf 'norows\n' >"$JOURNAL_STATE"
  printf '[boot]\nsystemd=true\n' >"$WSLCONF"
  export CP_FAKE_DOCKER_FAIL=0 CP_FAKE_SYSTEMCTL_FAIL=0 CP_FAKE_SYSTEM_STATE=running
  export CP_FAKE_UNIT_ACTIVE=active CP_FAKE_UNIT_ENABLED=enabled
  export CP_FAKE_UNAME_S=Linux CP_FAKE_UNAME_M=x86_64
  export CP_FAKE_UNAME_R='6.18.58.1-microsoft-standard-WSL2'
  export CP_FAKE_LINGER=no CP_FAKE_LOGINCTL_FAIL=0
  export CP_FAKE_CURL_FAIL=0 CP_FAKE_DOCKER_PS='' CP_FAKE_DOCKER_PS_FAIL=0
  export CP_FAKE_NA_START_FAIL='' CP_FAKE_NA_PIDFILE=none CP_FAKE_NA_PIDFILE_PID="$LIVED"
  export CP_FAKE_JOURNAL_ERR=0
  export CP_FAKE_STATE_FILE="$JOURNAL_STATE" DEVTEAM_MROOT="$CHECKOUT"
  export CP_FAKE_EVENTS_FILE="$RIDE_EVENTS"
  export DEVTEAM_CP_MROOT="$CHECKOUT" DEVTEAM_CP_WSLCONF="$WSLCONF"
  export CP_FAKE_DOCKER_LOG="$DOCKER_LOG" CP_FAKE_SYSTEMCTL_LOG="$SYSTEMCTL_LOG"
  export CP_FAKE_JOURNAL_LOG="$JOURNAL_LOG" CP_FAKE_AGENT_LOG="$AGENT_LOG"
  export CP_FAKE_CURL_LOG="$CURL_LOG" CP_FAKE_LOGINCTL_LOG="$LOGINCTL_LOG"
  export CP_FAKE_STOP_FLAG="$STOP_FLAG"
  export CP_FAKE_DB_CREATE_LOG="$DB_CREATE_LOG"
  export CP_HTTP_TIMEOUT=1 CP_HTTP_WAIT=1 CP_DOCKER_PS_TIMEOUT=2 CP_ASSUME_TTY=0
  export CP_RIDE_WAIT=90 CP_RIDE_POLL=2
  export CP_FAKE_EXECUTABLE=0 CP_FAKE_SYSTEMCTL_EXEC=0 CP_FAKE_EXEC_RC=0
  export CP_FAKE_EXEC_LOG="$EXEC_LOG" CP_FAKE_UNIT_DIR="$UNIT_DIR"
  export CP_FAKE_SHOW_EMPTY=0 CP_FAKE_CHIEF_DB=''
  export CP_FAKE_START_TS=now
  # The SPEC-044 CDT-831 fixture hooks: the schema-moving chiefd restart and the
  # journal that stops answering after it (both off by default).
  export CP_FAKE_DB_SCHEMA_MIGRATE=0 CP_FAKE_JOURNAL_BREAK_ON_RESTART=0
  export CP_FAKE_JOURNAL_BREAK_FILE="$STATE/journal-broken"
  # The SPEC-044 CDT-889 AC3 fixture hooks: the exact run set `journalctl list`
  # answers, and the enumeration read that fails (both off by default — with
  # them unset the fake derives the set from the per-run state fixtures).
  export CP_FAKE_LIST_FILE="$STATE/journal-list" CP_FAKE_LIST_ERR=0
  export CP_FAKE_LIST_BREAK_FILE="$STATE/journal-list-broken"
  rm -f -- "$CP_FAKE_LIST_FILE" "$CP_FAKE_LIST_BREAK_FILE"
  export CP_FAKE_DB_MIGRATE_LOG="$MIGRATE_LOG"
  # The SPEC-044 CDT-832 fixture hooks: the rows and schema the discarded chiefd
  # leaves behind, the unreadable journal at the stop moment, the refusing
  # served-version read (all off by default).
  export CP_FAKE_DB_ROWS_ON_RESTART='' CP_FAKE_DB_SCHEMA_BUMP='' CP_FAKE_DB_STOP_BREAK=0
  export CP_FAKE_DB_SCHEMA_ONLY='' CP_FAKE_DB_DUP_KEY_ON_RESTART=''
  # The SPEC-044 CDT-840 fixture hooks: the shim scopes systemd answers for the
  # ride row's scope evidence (AC4), the scopes systemd frees on the restart
  # (AC4's transient-scope shape), and the effects the restored build refuses to
  # replay (AC2). All off by default.
  export CP_FAKE_SHIM_SCOPES='' CP_FAKE_SHIM_SCOPES_GONE='' CP_FAKE_REPLAY_REFUSES=''
  export CP_FAKE_SHIM_SCOPES_GONE_AFTER=1
  export CP_FAKE_RESTART_COUNT_FILE="$STATE/restarts"
  export CP_FAKE_REPLAY_AFTER_RESTARTS=1
  : >"$CP_FAKE_RESTART_COUNT_FILE"
  export CP_FAKE_VERSION_REFUSE='' CP_FAKE_VERSION_REFUSE_FILE="$STATE/version-refusals"
  # The served-version bound follows CP_RIDE_WAIT (the driver's default), so
  # unset it and let each case's CP_RIDE_WAIT set it.
  unset CP_VERSION_WAIT
  # SPEC-044 CDT-840 AC2: the replay-pass bounds follow the ride window (the
  # driver's default), so unset them and let each case set them.
  unset CP_REPLAY_MAX CP_REPLAY_WAIT
  rm -f -- "$CP_FAKE_JOURNAL_BREAK_FILE" "$MIGRATE_LOG.migrated" "$MIGRATE_LOG.rows"
  rm -f -- "$MIGRATE_LOG.restamped" "$MIGRATE_LOG.dupkey"
  : >"$MIGRATE_LOG"; : >"$CP_FAKE_VERSION_REFUSE_FILE"
  # The identity the running chiefd serves on GET /v1/version (CDT-678 AC2).
  export CP_FAKE_CHIEF_VERSION='0.4.0' CP_FAKE_CHIEF_COMMIT='abc1234'
  export CP_FAKE_VERSION_FAIL=0 CP_FAKE_VERSION_NO_FIELD=0
  # The host CLI the native runner spawns lives in a user CLI dir the install
  # probes (CDT-666): ~/.grok/bin. The service PATH is what resolves it.
  mkdir -p "$HOME/.grok/bin"
  printf '#!/usr/bin/env bash\nexit 0\n' >"$HOME/.grok/bin/grok"
  chmod 755 "$HOME/.grok/bin/grok"
  rm -f -- "$NODE_JSON"
  unset CP_IMAGE DEVTEAM_RUN_DB DEVTEAM_RUNNER DEVTEAM_CP_IMAGE
}

run_setup() { # run_setup [args...] -> OUT (combined), RC
  OUT=$(bash "$SETUP" "$@" 2>&1)
  RC=$?
}

set_journal() { # set_journal <json|norows>
  printf '%s\n' "$1" >"$JOURNAL_STATE"
}

set_run_journal() { # set_run_journal <run-id> <json> — one run's state row
  printf '%s\n' "$2" >"$JOURNAL_STATE.$1"
}

# SPEC-044 CDT-831 AC4: an ACTIVE run on the served board is a rider, so a case
# that leaves the probe run `running` at install time owes it a readable journal
# and a road for the restarted chiefd. Without the rows its ride verdict is
# `unreadable`, which is a FAIL by design, not a probe-flow result.
probe_rides() { # probe_rides — the probe run carries rows and rides the restart
  printf '%s\n' \
    "{\"seq\":1,\"ts\":\"2026-12-14T09:00:00Z\",\"run_id\":\"$PROBE_ID\",\"kind\":\"run_started\",\"payload\":{\"model\":\"native\"}}" \
    >"$RIDE_EVENTS.$PROBE_ID"
  printf '%s\n' \
    "{\"seq\":2,\"ts\":\"2026-12-14T09:01:00Z\",\"run_id\":\"$PROBE_ID\",\"kind\":\"stint_started\",\"payload\":{\"stint\":2,\"label\":\"adopted attempt 1\"}}" \
    >"$RIDE_EVENTS.$PROBE_ID.after"
}

fmt_ts() { # fmt_ts <epoch-offset> -> RFC 3339 UTC, the journal's own shape
  local at
  at=$(( $(date +%s) + ${1:-0} ))
  date -u -d "@$at" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null ||
    date -u -r "$at" +%Y-%m-%dT%H:%M:%SZ
}

footer_of() { printf '%s\n' "$OUT" | grep -E '^[0-9]+ pass / [0-9]+ warn / [0-9]+ fail / [0-9]+ skip$' | tail -n 1; }

row_of() { # row_of <id> -> the whole row line, empty when absent
  printf '%s\n' "$OUT" | grep -E "^[A-Z]+ \| $1 \|" | head -n 1
}

status_of() { # status_of <id> -> PASS|WARN|FAIL|SKIP|''
  row_of "$1" | cut -d'|' -f1 | tr -d '[:space:]'
}

row_with_fixit() { # row_with_fixit <id> -> the row plus its fix-it line
  printf '%s\n' "$OUT" | awk -v id="$1" '
    {
      n = split($0, a, "|")
      if (n >= 3 && a[2] == " " id " ") {
        print $0
        if ((getline nl) > 0 && index(nl, "fix-it:") > 0) print nl
        exit
      }
    }'
}

snapshot_tree() { # snapshot_tree <root> <out> — path|mode|mtime|cksum per file
  (
    cd "$1" || exit 1
    find . \( -type f -o -type l \) 2>/dev/null | LC_ALL=C sort | while IFS= read -r f || [ -n "$f" ]; do
      [ -n "$f" ] || continue
      printf '%s|%s|%s|%s\n' "$f" "$(mode_of "$f" 2>/dev/null)" \
        "$(mtime_of "$f" 2>/dev/null)" "$(cksum "$f" 2>/dev/null | awk '{print $2 "-" $3}')"
    done
  ) >"$2"
}

journal_intact() { [ -f "$JOURNAL" ] && cmp -s "$JOURNAL" "$SCRATCH/journal.copy"; }

# ---- 1. the module contract and dispatch (SPEC-043 M1, AC12) -----------------

if bash "$SETUP" --help >/dev/null 2>&1; then
  ok "--help exits 0"
else
  bad "--help did not exit 0"
fi
OUT=$(bash "$SETUP" --help 2>&1)
if has 'Usage:' && has '--status' && has '--uninstall' && has '63'; then
  ok "the usage block names every mode and the exit-code contract"
else
  bad "the usage block is incomplete: $OUT"
fi

run_setup --bogus
if [ "$RC" -eq 64 ]; then
  ok "an unknown flag exits 64 (SPEC-043 M7 usage error)"
else
  bad "unknown flag rc=$RC, expected 64"
fi
run_setup --status --uninstall
if [ "$RC" -eq 64 ]; then
  ok "two modes in one run exit 64 (SPEC-043 M1 is one mode per run)"
else
  bad "combined modes rc=$RC, expected 64"
fi
run_setup --status extra
if [ "$RC" -eq 64 ]; then
  ok "a positional argument exits 64"
else
  bad "positional argument rc=$RC, expected 64"
fi

# ---- 2. static guards (AC4, AC11, M11 ruling, single home) -------------------

CODE=$(sed -e 's/#.*$//' "$SETUP")
if printf '%s\n' "$CODE" | grep -Eq -e '(^|[;&|(`$])[[:space:]]*(sudo|pkexec)([[:space:]]|$)'; then
  bad "setup.sh runs an elevation command in code position (AC4 static)"
else
  ok "setup.sh has no elevation command in code position (AC4 static)"
fi
STOP_RE='(^|[;&|(`$])[[:space:]]*[A-Za-z0-9_./$-]*node-agent[A-Za-z0-9_./$-]*[[:space:]]+stop([[:space:]]|$)'
if printf '%s\n' "$CODE" | grep -Eq -e "$STOP_RE" -e 'stop[[:space:]]+--run-id'; then
  bad "setup.sh stops the probe run — the T0 § Q1b ruling forbids it"
else
  ok "setup.sh contains no node-agent stop (the fixed probe id stays usable)"
fi
if [ "$(count_lines 'docker\.io/' "$SETUP")" = '0' ] && [ "$(count_lines 'golang:' "$SETUP")" = '0' ]; then
  ok "setup.sh references no image — the pin lives in units.sh (AC4)"
else
  bad "setup.sh carries an image reference of its own (AC4)"
fi
if grep -qF -e 'control-plane/dist/' "$SETUP"; then
  ok "setup.sh names the service CLIs by their control-plane/dist/ path (AC11)"
else
  bad "setup.sh has no control-plane/dist/ path"
fi
if grep -Eq -e 'PATH=.*\$BIN_DIR' -e 'ln -s.*bin' "$SETUP"; then
  bad "setup.sh puts a service CLI on PATH (AC11)"
else
  ok "setup.sh never puts a service CLI on PATH (AC11 static)"
fi

# One home for the table body and footer: no second renderer in the shipped
# tree. A suite that quotes the format string in a pattern is not a renderer.
renderer_homes() {
  grep -rl -- '%-4s | %s | %s' "$PLUGIN_ROOT/skills" "$PLUGIN_ROOT/commands" "$PLUGIN_ROOT/agents" 2>/dev/null |
    grep -v -e '/test\.sh$' -e '/test-' -e '-test\.sh$' || true
}
HOMES=$(renderer_homes)
if [ "$(printf '%s\n' "$HOMES" | grep -c . || true)" = '1' ] &&
  [ "$HOMES" = "$RECORD" ]; then
  ok "the PASS/WARN/FAIL table body has exactly one home: skills/lib/record-status.sh"
else
  bad "the table renderer is duplicated: $(printf '%s\n' "$HOMES" | tr '\n' ' ')"
fi
if grep -qF -e 'skills/lib/record-status.sh' "$PLUGIN_ROOT/skills/doctor/checks/lib.sh" &&
  grep -qF -e 'render_status_rows' "$PLUGIN_ROOT/skills/doctor/checks/report.sh" &&
  grep -qF -e 'status_footer' "$PLUGIN_ROOT/skills/doctor/checks/report.sh"; then
  ok "doctor sources the shared pair (record_status + render_status_rows + status_footer)"
else
  bad "doctor no longer renders through skills/lib/record-status.sh"
fi
SRC=$(mktemp -d "$TMPDIR/rs-src.XXXXXX")
( cd "$SRC" && bash -c ". \"$RECORD\"" >"$SRC/out" 2>&1 )
RS_RC=$?
if [ "$RS_RC" -eq 0 ] && [ ! -s "$SRC/out" ] &&
  [ "$(ls -A "$SRC" | grep -c . || true)" = '1' ]; then
  ok "record-status.sh is side-effect-free: no output, no file, rc 0"
else
  bad "sourcing record-status.sh produced output/files (rc $RS_RC): $(cat "$SRC/out" 2>/dev/null)"
fi
UNIT=$(bash -c ". \"$RECORD\"
record_status a g PASS 'is fine' ''
record_status b g WARN 'is shaky' 'do this'
record_status c g SKIP 'n/a' ''
render_status_rows
status_footer
status_exit_code; echo \"exitcode=\$?\"
record_status d g FAIL 'is broken' 'fix this'
status_exit_code; echo \"exitcode=\$?\"" 2>&1)
if printf '%s\n' "$UNIT" | grep -qF -e 'WARN | b | is shaky' &&
  printf '%s\n' "$UNIT" | grep -qF -e '       fix-it: do this' &&
  ! printf '%s\n' "$UNIT" | grep -qF -e 'fix-it: n/a' &&
  printf '%s\n' "$UNIT" | grep -qF -e '1 pass / 1 warn / 0 fail / 1 skip' &&
  printf '%s\n' "$UNIT" | grep -qF -e 'exitcode=0' &&
  printf '%s\n' "$UNIT" | grep -qF -e 'exitcode=2'; then
  ok "record-status: render, fix-it rule, footer, and the 0/2 exit code (SPEC-043 M6/M7)"
else
  bad "record-status unit behaviour: $UNIT"
fi

# ---- 3. fresh install reaches the verify table (AC1) -------------------------

reset_state
run_setup
if [ "$RC" -eq 0 ]; then
  ok "fresh install exits 0 (SPEC-043 M7: PASS/WARN rows only)"
else
  bad "fresh install rc=$RC — out: $OUT"
fi
for b in '== preflight ==' '== build ==' '== install ==' '== verify =='; do
  if has "$b"; then
    ok "install prints the phase banner: $b"
  else
    bad "install printed no banner for: $b"
  fi
done
if [ "$(footer_of)" = '11 pass / 4 warn / 0 fail / 0 skip' ]; then
  ok "AC1 table: every row PASS except linger, the two Windows-side rows, and the phone channel's off default (SPEC-064 AC3)"
else
  bad "AC1 footer is $(footer_of), expected '11 pass / 4 warn / 0 fail / 0 skip' — out: $OUT"
fi
for pair in 'controlplane.units.chiefd:PASS' 'controlplane.node-agent:PASS' \
  'controlplane.chiefd.api:PASS' 'controlplane.chiefd.journal:PASS' 'controlplane.chiefd.env:PASS' \
  'controlplane.chiefd.currency:PASS' 'controlplane.chiefd.ride:PASS' \
  'controlplane.probe:PASS' 'controlplane.probe.hygiene:PASS' \
  'controlplane.runner:PASS' 'controlplane.wsl2.systemd:PASS' \
  'controlplane.linger:WARN' 'controlplane.wsl2.autostart:WARN' 'controlplane.wsl2.idletimeout:WARN'; do
  id=${pair%:*}
  want=${pair#*:}
  got=$(status_of "$id")
  if [ "$got" = "$want" ]; then
    ok "row $id = $want"
  else
    bad "row $id = '${got:-absent}', expected $want"
  fi
done
if [ -x "$BA" ] && [ -x "$BC" ] && [ -x "$BS" ]; then
  ok "install placed node-agent, chiefd and chief-shim under \$HOME/.local/bin (M3, SPEC-044 AC1)"
else
  bad "install placed no binaries"
fi
if [ -f "$UC" ] && [ "$(mode_of "$UC")" = '644' ] && [ ! -e "$UL" ]; then
  ok "install wrote the chiefd unit at mode 644 and no node-agent unit (M3/M5, D1)"
else
  bad "unit files are wrong (chiefd mode $(mode_of "$UC" 2>/dev/null), node-agent unit present: $([ -e "$UL" ] && echo yes || echo no))"
fi
if [ -z "$(ls -A "$BIN_DIR" | grep -v -e '^node-agent$' -e '^chiefd$' -e '^chief-shim$' || true)" ]; then
  ok "install puts no journalctl in ~/.local/bin (AC11)"
else
  bad "~/.local/bin holds more than the three binaries: $(ls -A "$BIN_DIR" | tr '\n' ' ')"
fi
if grep -qF -e '--user daemon-reload' "$SYSTEMCTL_LOG" &&
  grep -qF -e '--user enable --now dev-team-chiefd.service' "$SYSTEMCTL_LOG" &&
  ! grep -qF -e 'dev-team-node-agent.service' "$SYSTEMCTL_LOG"; then
  ok "install enabled the chiefd unit and no node-agent unit (SPEC-043 M5, D1)"
else
  bad "install did not enable the units: $(tr '\n' '|' <"$SYSTEMCTL_LOG")"
fi
if [ "$(count_lines "$APPROVED" "$DOCKER_LOG")" = '4' ]; then
  ok "the build ran four times on the approved digest (node-agent, chiefd, chief-shim, journalctl)"
else
  bad "approved-digest build count is $(count_lines "$APPROVED" "$DOCKER_LOG"), expected 4"
fi
if [ -x "$CHECKOUT/control-plane/dist/journalctl" ]; then
  ok "the journal CLI is built into control-plane/dist (SPEC-043 M11)"
else
  bad "control-plane/dist/journalctl is missing"
fi
if grep -qF -e "$CHECKOUT/control-plane/dist/journalctl read --run-id $PROBE_ID --state" "$JOURNAL_LOG"; then
  ok "the probe state is read through the dist path with --state (AC11, M12 branch)"
else
  bad "the journal state read is not the dist-path call: $(tr '\n' '|' <"$JOURNAL_LOG")"
fi
if grep -qF -e "--db $CHECKOUT/.claude/runs/run.db" "$JOURNAL_LOG"; then
  ok "the journal read names the shared run.db path (T0 probe setup)"
else
  bad "the journal read carries no --db path"
fi
if grep -qF -e "$CHECKOUT/control-plane/dist/node-agent start --run-id $PROBE_ID --command true" "$AGENT_LOG"; then
  ok "the probe starts with start --command <no-op> only (SPEC-043 M11, AC13)"
else
  bad "the probe start is not the expected call: $(tr '\n' '|' <"$AGENT_LOG")"
fi
if grep -F -e "start --run-id $PROBE_ID" "$AGENT_LOG" | grep -qF -e '[DEVTEAM_RUNNER=native]'; then
  ok "M11/D2: a node with no selection carries DEVTEAM_RUNNER=native on the start child"
else
  bad "the probe start carried no runner override: $(tr '\n' '|' <"$AGENT_LOG")"
fi
if [ ! -e "$NODE_JSON" ]; then
  ok "M11/D2: the override wrote no node.json (record-ownership row 14 stays untouched)"
else
  bad "the probe wrote $NODE_JSON — SPEC-043 MUST NOT"
fi
if [ -n "$(printf '%s\n' "$OUT" | grep '^DEVTEAM_RUNNER=' || true)" ]; then
  bad "the driver leaked its own DEVTEAM_RUNNER into a report line"
else
  ok "the driver reports no DEVTEAM_RUNNER of its own (the override is child-only)"
fi
if [ "$(count_lines ' start ' "$AGENT_LOG")" = '1' ] && [ ! -s "$STOP_FLAG" ]; then
  ok "exactly one start and zero stop calls against the fixed probe id (spec § Q1b)"
else
  bad "probe verb count wrong: starts=$(count_lines ' start ' "$AGENT_LOG"), stop flag $(wc -c <"$STOP_FLAG") bytes"
fi
if has 'journal state completed'; then
  ok "the probe row reads the journal state, not node-agent status (spec § Q1a)"
else
  bad "the probe row does not quote the journal state"
fi
if has 'no leftover runner process, pidfile, or container'; then
  ok "AC13 hygiene: pidfile absent, no runner, no container (start rc 0)"
else
  bad "AC13 hygiene row is wrong: $(row_of controlplane.probe.hygiene)"
fi
if grep -qF -e 'ps --format' "$DOCKER_LOG"; then
  ok "the hygiene probe inspects containers with docker ps (M11: no leftover container)"
else
  bad "the hygiene probe ran no container scan"
fi
if journal_intact; then
  ok "install leaves the run journal byte-identical (M9 / ADR 0001)"
else
  bad "install touched the journal"
fi
if grep -qF -e '127.0.0.1:8090/v1/runs' "$CURL_LOG"; then
  ok "the chiefd row GETs the /v1 API on loopback:8090 (SPEC-043 M6)"
else
  bad "the chiefd row did not GET loopback: $(tr '\n' '|' <"$CURL_LOG")"
fi
if ! grep -Eq -e 'http://(0\.0\.0\.0|\[::\])' "$CURL_LOG"; then
  ok "no probe widens the bind beyond loopback (AC13)"
else
  bad "a probe reached a non-loopback address"
fi

# ---- 4. the linger row (AC10) ------------------------------------------------

if has 'sudo loginctl enable-linger "'; then
  ok "AC10: the exact sudo loginctl enable-linger line is printed"
else
  bad "AC10: no enable-linger line: $(row_of controlplane.linger)"
fi
if has 'no terminal for the M10 answer'; then
  ok "AC10: a driver with no terminal never blocks on the answer"
else
  bad "AC10: the no-terminal path did not report itself"
fi
reset_state
export CP_FAKE_LINGER=yes
run_setup
if [ "$(status_of controlplane.linger)" = 'PASS' ] && [ "$RC" -eq 0 ]; then
  ok "AC10: a later run reports PASS once linger is on"
else
  bad "AC10 linger=yes gave $(status_of controlplane.linger) rc $RC"
fi
reset_state
export CP_ASSUME_TTY=1
OUT=$(printf 'y\n' | bash "$SETUP" 2>&1); RC=$?
if has 'continuing without linger' && [ "$(status_of controlplane.wsl2.idletimeout)" = 'WARN' ] && [ "$RC" -eq 0 ]; then
  ok "AC10: the documented continue answer finishes the table (rc 0)"
else
  bad "AC10 continue path: rc=$RC — $(footer_of)"
fi
OUT=$(printf 's\n' | bash "$SETUP" 2>&1); RC=$?
if has 'skipping the remaining rows' && [ "$(status_of controlplane.wsl2.autostart)" = 'SKIP' ] &&
  [ "$(status_of controlplane.wsl2.idletimeout)" = 'SKIP' ] && [ "$RC" -eq 0 ]; then
  ok "AC10: the documented skip answer records SKIP rows and keeps the exit code"
else
  bad "AC10 skip path: rc=$RC, autostart=$(status_of controlplane.wsl2.autostart)"
fi
export CP_ASSUME_TTY=0
reset_state
# The answer with no trailing newline (a wrapper that pipes it).
OUT=$(printf 'y' | CP_ASSUME_TTY=1 bash "$SETUP" 2>&1); RC=$?
if has 'continuing without linger' && [ "$RC" -eq 0 ]; then
  ok "AC10: an answer with no trailing newline is read, not treated as EOF"
else
  bad "AC10 no-newline answer: rc=$RC — out: $(printf '%s\n' "$OUT" | tail -n 2)"
fi
reset_state
export CP_FAKE_LOGINCTL_FAIL=1
run_setup
if [ "$(status_of controlplane.linger)" = 'WARN' ] && [ "$RC" -eq 0 ]; then
  ok "AC10: an unreadable linger answer is WARN, never FAIL"
else
  bad "AC10 loginctl-fail gave $(status_of controlplane.linger) rc $RC"
fi
reset_state

# ---- 5. M12 idempotent second run (AC2) --------------------------------------

reset_state
run_setup
if [ "$RC" -ne 0 ]; then
  bad "the install that sets up the idempotency case failed (rc $RC)"
fi
touch_ago "$UC" 300; touch_ago "$BA" 300; touch_ago "$BC" 300
UC_M=$(mtime_of "$UC"); UC_B=$(cksum "$UC" | awk '{print $2}')
: >"$JOURNAL_LOG"
: >"$DOCKER_LOG"
# Scope the systemctl log to the second run: the first run is a fresh install,
# which restarts on the write it made (CDT-670 AC1).
cp -- "$SYSTEMCTL_LOG" "$SCRATCH/systemctl-first.log"
: >"$SYSTEMCTL_LOG"
run_setup
if [ "$RC" -eq 0 ]; then
  ok "M12: the second immediate run exits 0 with the same verdict"
else
  bad "M12: second run rc=$RC — out: $OUT"
fi
if [ "$(footer_of)" = '11 pass / 4 warn / 0 fail / 0 skip' ]; then
  ok "M12: the second run reproduces the same footer (AC2 same verdict)"
else
  bad "M12: second footer is $(footer_of)"
fi
if [ "$(printf '%s\n' "$OUT" | grep -c '^unchanged:' || true)" = '4' ]; then
  ok "M12: all four targets report unchanged (byte-identical unit file)"
else
  bad "M12: unchanged count is $(printf '%s\n' "$OUT" | grep -c '^unchanged:' || true), expected 4"
fi
if [ "$(mtime_of "$UC")" = "$UC_M" ] && [ "$(cksum "$UC" | awk '{print $2}')" = "$UC_B" ]; then
  ok "AC2: the unit file is untouched — same mtime, same bytes"
else
  bad "AC2: the unit file was rewritten on the second run"
fi
if grep -qF -e 'is-active' "$SYSTEMCTL_LOG" && ! grep -qF -e ' restart ' "$SYSTEMCTL_LOG"; then
  ok "M12: the no-op run and verify read is-active and run no restart (CDT-670 AC2)"
else
  bad "M12: the no-op run restarted a unit: $(tr '\n' '|' <"$SYSTEMCTL_LOG")"
fi
if grep -qF -e '--user restart dev-team-chiefd.service' "$SCRATCH/systemctl-first.log"; then
  ok "CDT-670 AC1: the fresh install that wrote the binaries restarted the chiefd unit"
else
  bad "CDT-670 AC1: the fresh install ran no restart — verify must find a current process"
fi
if [ "$(count_lines ' start ' "$AGENT_LOG")" = '1' ]; then
  ok "AC2: no duplicate probe run — one start across both runs (spec § Q1a)"
else
  bad "AC2: probe starts across two runs = $(count_lines ' start ' "$AGENT_LOG")"
fi
if has 'journal state completed'; then
  ok "M12: the driver re-used the recorded outcome of the completed probe"
else
  bad "M12: the re-run did not report the recorded outcome"
fi
if has 'built: control-plane/dist/journalctl' &&
  grep -qF -e './cmd/journalctl' "$DOCKER_LOG"; then
  ok "SPEC-044 CDT-831 AC1: install mode rebuilds the journal CLI on every run (the M12 skip is gone)"
else
  bad "CDT-831 AC1: the journal CLI was not rebuilt on the second run — out: $(printf '%s\n' "$OUT" | grep -e 'journalctl' | tr '\n' '|')"
fi
if ! has 'not rebuilt'; then
  ok "CDT-831 AC1: no install path reports a stale journal CLI as good enough"
else
  bad "CDT-831 AC1: the install reported 'not rebuilt' — a stale reader can outlive the chiefd it reads"
fi

# ---- 6. --status writes nothing (SPEC-043 M1) --------------------------------

reset_state
run_setup
if [ "$RC" -ne 0 ]; then
  bad "the install that sets up the --status case failed (rc $RC)"
fi
: >"$DOCKER_LOG"; : >"$AGENT_LOG"; : >"$SYSTEMCTL_LOG"
snap_a="$SCRATCH/snap-a"; snap_b="$SCRATCH/snap-b"
snapshot_tree "$CHECKOUT" "$snap_a"
snapshot_tree "$HOME" "$SCRATCH/snap-home-a"
run_setup --status
if [ "$RC" -eq 0 ]; then
  ok "--status exits 0 on an installed node"
else
  bad "--status rc=$RC — out: $OUT"
fi
snapshot_tree "$CHECKOUT" "$snap_b"
snapshot_tree "$HOME" "$SCRATCH/snap-home-b"
if cmp -s "$snap_a" "$snap_b" && cmp -s "$SCRATCH/snap-home-a" "$SCRATCH/snap-home-b"; then
  ok "M1: --status wrote nothing (checkout and \$HOME snapshots identical)"
else
  bad "--status wrote: $(diff "$snap_a" "$snap_b" 2>&1 | head -n 4)"
fi
if ! grep -qF -e 'run --rm' "$DOCKER_LOG" && ! grep -qF -e ' start --run-id' "$AGENT_LOG"; then
  ok "M1: --status builds nothing (no container run) and starts no probe"
else
  bad "--status built or spawned: docker=$(tr '\n' '|' <"$DOCKER_LOG") agent=$(tr '\n' '|' <"$AGENT_LOG")"
fi
if grep -qF -e "$BA status-node" "$AGENT_LOG"; then
  ok "M6: --status reads the INSTALLED node agent with the read-only status-node verb (AC1)"
else
  bad "--status ran no installed-binary status-node read: $(tr '\n' '|' <"$AGENT_LOG")"
fi
if grep -qF -e 'is-active' "$SYSTEMCTL_LOG" &&
  ! grep -Eq -e '(^|[[:space:]])enable([[:space:]]|$)' -e 'daemon-reload' -e '(^|[[:space:]])stop([[:space:]]|$)' "$SYSTEMCTL_LOG"; then
  ok "M1: --status reads unit state only (no enable, reload, or stop)"
else
  bad "--status changed units: $(tr '\n' '|' <"$SYSTEMCTL_LOG")"
fi
if has '== preflight ==' && ! has '== build ==' && ! has '== install =='; then
  ok "M1: --status prints the read-only preflight only"
else
  bad "--status printed an install phase"
fi
# A node with no journal at all. journal.OpenPath creates the database a read
# asks for, so the driver MUST skip the read: --status leaves nothing behind.
reset_state
rm -f -- "$JOURNAL"
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.probe)" = 'WARN' ]; then
  ok "M1: --status on a node with no journal is a WARN probe row and exits 0"
else
  bad "M1 no-journal: rc=$RC probe=$(status_of controlplane.probe) — out: $OUT"
fi
if [ ! -e "$JOURNAL" ] && [ ! -s "$DB_CREATE_LOG" ]; then
  ok "M1: the journal read was skipped — no database appeared at $JOURNAL"
else
  bad "M1: --status created the journal database: $(tr '\n' '|' <"$DB_CREATE_LOG")"
fi
if ! grep -qF -e ' read --run-id' "$JOURNAL_LOG"; then
  ok "M1: no journal CLI call runs on a node with no journal"
else
  bad "M1: the journal CLI ran with no journal present: $(tr '\n' '|' <"$JOURNAL_LOG")"
fi
# The same node shape with the journal CLI already built: the M1 guard, not a
# missing CLI, is what keeps the read away.
reset_state
run_setup
if [ "$RC" -ne 0 ]; then
  bad "the install that sets up the built-no-journal case failed (rc $RC)"
fi
rm -f -- "$JOURNAL"
: >"$JOURNAL_LOG"; : >"$DB_CREATE_LOG"
snapshot_tree "$CHECKOUT/.claude" "$SCRATCH/snap-nj-a"
run_setup --status
snapshot_tree "$CHECKOUT/.claude" "$SCRATCH/snap-nj-b"
if [ "$(status_of controlplane.probe)" = 'WARN' ] &&
  row_of controlplane.probe | grep -qF -e "no journal database at $JOURNAL" &&
  [ ! -e "$JOURNAL" ] && [ ! -s "$DB_CREATE_LOG" ] &&
  cmp -s "$SCRATCH/snap-nj-a" "$SCRATCH/snap-nj-b" &&
  ! grep -qF -e ' read --run-id' "$JOURNAL_LOG"; then
  ok "M1: a built node with no journal file names it, reads nothing, and recreates nothing"
else
  bad "M1 built-no-journal: probe=$(status_of controlplane.probe) row=$(row_of controlplane.probe) db=$([ -e "$JOURNAL" ] && echo present || echo absent) diff=$(diff "$SCRATCH/snap-nj-a" "$SCRATCH/snap-nj-b" 2>&1 | head -n 3)"
fi
reset_state
# An uninstalled node: the fake unit state and the fake API both say "absent".
export CP_FAKE_UNIT_ACTIVE=inactive CP_FAKE_UNIT_ENABLED=not-found CP_FAKE_CURL_FAIL=1
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(footer_of)" = '2 pass / 11 warn / 0 fail / 2 skip' ]; then
  ok "--status on an uninstalled node stays WARN-only and exits 0 (the service is opt-in)"
else
  bad "--status uninstalled: rc=$RC footer=$(footer_of) — out: $OUT"
fi
if [ "$(status_of controlplane.probe)" = 'WARN' ]; then
  ok "--status never starts the probe: an absent probe is WARN with the fix line"
else
  bad "--status probe row is $(status_of controlplane.probe), expected WARN"
fi
# The build output is not an install (SPEC-043 M3/M6): with the dist/ copy
# present and the installed binary removed, the row is a WARN that names the
# install path, and the driver never invokes the dist copy.
reset_state
run_setup
if [ "$RC" -ne 0 ]; then
  bad "the install that sets up the dist-only case failed (rc $RC)"
fi
rm -f -- "$BA"
: >"$AGENT_LOG"
export CP_FAKE_UNIT_ACTIVE=inactive CP_FAKE_UNIT_ENABLED=not-found CP_FAKE_CURL_FAIL=1
run_setup --status
if [ "$(status_of controlplane.node-agent)" = 'WARN' ] &&
  row_with_fixit controlplane.node-agent | grep -qF -e "$BA" &&
  ! grep -qF -e "$CHECKOUT/control-plane/dist/node-agent status-node" "$AGENT_LOG"; then
  ok "M6: a node with only the control-plane/dist/ copy is WARN naming $BA — build output never reads as installed"
else
  bad "M6 dist-only node: status=$(status_of controlplane.node-agent) row=$(row_of controlplane.node-agent)"
fi

# ---- 7. uninstall: journal intact (AC3, M9) ----------------------------------

reset_state
run_setup
if [ "$RC" -ne 0 ]; then
  bad "the install that sets up the uninstall case failed (rc $RC)"
fi
: >"$SYSTEMCTL_LOG"; : >"$AGENT_LOG"; : >"$JOURNAL_LOG"; : >"$DOCKER_LOG"
run_setup --uninstall
if [ "$RC" -eq 0 ]; then
  ok "AC3: --uninstall exits 0 (SPEC-043 M9)"
else
  bad "--uninstall rc=$RC — out: $OUT"
fi
if [ ! -e "$BA" ] && [ ! -e "$BC" ] && [ ! -e "$UL" ] && [ ! -e "$UC" ]; then
  ok "AC3: --uninstall removed the chiefd unit and both binaries (the agent CLI too)"
else
  bad "--uninstall left an install target behind"
fi
for needle in '--user stop dev-team-chiefd.service' '--user disable dev-team-chiefd.service' \
  '--user daemon-reload' '--user reset-failed'; do
  if grep -qF -e "$needle" "$SYSTEMCTL_LOG"; then
    ok "AC3: uninstall ran systemctl $needle (M9)"
  else
    bad "AC3: uninstall did not run systemctl $needle: $(tr '\n' '|' <"$SYSTEMCTL_LOG")"
  fi
done
dr_line=$(grep -n -F -e '--user daemon-reload' "$SYSTEMCTL_LOG" | head -n 1 | cut -d: -f1)
rf_line=$(grep -n -F -e '--user reset-failed' "$SYSTEMCTL_LOG" | head -n 1 | cut -d: -f1)
if [ -n "$dr_line" ] && [ -n "$rf_line" ] && [ "$dr_line" -lt "$rf_line" ]; then
  ok "AC3: reset-failed runs after daemon-reload — the manager leaves the failed state (M9)"
else
  bad "AC3: reset-failed did not follow daemon-reload (dr=${dr_line:-none} rf=${rf_line:-none})"
fi
if journal_intact; then
  ok "AC3: the journal is untouched and present after uninstall"
else
  bad "--uninstall touched the journal"
fi
if has 'Windows-side steps' && has 'Task Scheduler' && has '.wslconfig'; then
  ok "AC3: the Windows-side removal steps are printed, Windows is never touched"
else
  bad "--uninstall printed no Windows steps"
fi
if [ ! -s "$DOCKER_LOG" ] && [ ! -s "$AGENT_LOG" ] && [ ! -s "$JOURNAL_LOG" ]; then
  ok "uninstall runs no build and no service CLI (M9 is removal only)"
else
  bad "uninstall ran a build or a service CLI"
fi
export CP_FAKE_UNIT_ACTIVE=inactive CP_FAKE_UNIT_ENABLED=not-found CP_FAKE_CURL_FAIL=1
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.units.chiefd)" = 'WARN' ]; then
  ok "AC3: --status after uninstall reads the journal and stays WARN-only"
else
  bad "post-uninstall --status: rc=$RC chiefd=$(status_of controlplane.units.chiefd)"
fi
reset_state
run_setup
if [ "$RC" -eq 0 ]; then
  ok "AC3: a subsequent install reaches the PASS table again"
else
  bad "reinstall after uninstall rc=$RC — out: $OUT"
fi

# ---- 8. the exit-code matrix (AC12) ------------------------------------------

reset_state
export CP_FAKE_UNIT_ACTIVE=inactive
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.units.chiefd)" = 'FAIL' ]; then
  ok "AC12: an inactive unit after install is a FAIL row and exit 2"
else
  bad "AC12 inactive-unit: rc=$RC chiefd=$(status_of controlplane.units.chiefd)"
fi
reset_state
export CP_FAKE_CURL_FAIL=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.api)" = 'FAIL' ]; then
  ok "AC12: chiefd not answering loopback:8090 is a FAIL row and exit 2"
else
  bad "AC12 curl-fail: rc=$RC api=$(status_of controlplane.chiefd.api)"
fi
reset_state
export CP_FAKE_UNAME_S=Darwin
run_setup
if [ "$RC" -eq 63 ] && [ ! -s "$DOCKER_LOG" ] && [ ! -e "$BA" ] && [ ! -e "$UL" ]; then
  ok "AC8: macOS exits 63 with zero side effects"
else
  bad "AC8 macOS: rc=$RC"
fi
reset_state
export CP_FAKE_SYSTEM_STATE=offline
run_setup
if [ "$RC" -eq 63 ] && [ ! -s "$DOCKER_LOG" ] && [ ! -e "$BA" ] && [ ! -e "$UL" ]; then
  ok "AC8: an unusable systemd user manager exits 63 with zero side effects"
else
  bad "AC8 systemd-offline: rc=$RC"
fi
reset_state
printf '[boot]\nsystemd=false\n' >"$WSLCONF"
run_setup
if [ "$RC" -eq 63 ] && [ ! -s "$DOCKER_LOG" ]; then
  ok "AC8: WSL2 with systemd off exits 63 with zero side effects"
else
  bad "AC8 wsl2 systemd=false: rc=$RC"
fi
reset_state
mkdir -p "$SCRATCH/no-gomod/control-plane"
export DEVTEAM_CP_MROOT="$SCRATCH/no-gomod"
run_setup
if [ "$RC" -eq 63 ] && [ ! -e "$BA" ]; then
  ok "AC5: a checkout without control-plane/go.mod exits 63 and writes nothing"
else
  bad "AC5 no-go.mod: rc=$RC"
fi
export DEVTEAM_CP_MROOT="$CHECKOUT"
reset_state
export CP_FAKE_DOCKER_FAIL=1
run_setup
if [ "$RC" -eq 2 ] && has 'build FAILED' && [ ! -e "$UL" ]; then
  ok "AC9: a build failure exits 2, names the phase, and enables nothing"
else
  bad "AC9 build-fail: rc=$RC — out: $OUT"
fi
reset_state
mv "$CHECKOUT/control-plane/cmd/journalctl" "$SCRATCH/journalctl-cmd"
run_setup
if [ "$RC" -eq 2 ] && has 'the journal CLI cannot be built' && [ ! -e "$BA" ] && [ ! -e "$UL" ]; then
  ok "AC5: a checkout with no cmd/journalctl stops before install (rc 2, nothing installed)"
else
  bad "AC5 no-cmd/journalctl: rc=$RC — out: $OUT"
fi
mv "$SCRATCH/journalctl-cmd" "$CHECKOUT/control-plane/cmd/journalctl" 2>/dev/null || true
reset_state
export CP_FAKE_SYSTEM_STATE=degraded
run_setup
if [ "$RC" -eq 0 ]; then
  ok "M2(b): a degraded user manager is a supported shape (rc 0)"
else
  bad "M2(b) degraded: rc=$RC — out: $OUT"
fi
reset_state
export CP_FAKE_UNIT_ENABLED=disabled
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.units.chiefd)" = 'WARN' ]; then
  ok "M5: an active unit that is not enabled is a WARN with the enable fix-it"
else
  bad "M5 not-enabled: rc=$RC chiefd=$(status_of controlplane.units.chiefd)"
fi
reset_state
OUT=$(SUDO_USER=root bash "$SETUP" 2>&1); RC=$?
if [ "$RC" -eq 2 ] && [ ! -s "$DOCKER_LOG" ] && [ ! -e "$BA" ]; then
  ok "AC4: an elevated shell is refused with rc 2 and zero side effects"
else
  bad "AC4 SUDO_USER: rc=$RC"
fi
reset_state

# ---- 9. the WSL2 rows (AC7) --------------------------------------------------

reset_state
run_setup
for id in controlplane.wsl2.systemd controlplane.wsl2.autostart controlplane.wsl2.idletimeout; do
  if [ -n "$(row_of "$id")" ]; then
    ok "AC7: the WSL2 node carries the $id row"
  else
    bad "AC7: no $id row on WSL2"
  fi
done
if [ "$(status_of controlplane.wsl2.systemd)" = 'PASS' ]; then
  ok "AC7(a): systemd=true in /etc/wsl.conf verifies from inside WSL"
else
  bad "AC7(a): row is $(status_of controlplane.wsl2.systemd)"
fi
AUTOSTART=$(row_with_fixit controlplane.wsl2.autostart)
case "$AUTOSTART" in
  *schtasks*dev-team-wsl-start*) ok "AC7(b): the logon-task row prints the exact schtasks step" ;;
  *) bad "AC7(b): the row has no exact step: $AUTOSTART" ;;
esac
case "$AUTOSTART" in
  *'/SC ONLOGON'*) ok "AC7(b): the operator step schedules it at logon" ;;
  *) bad "AC7(b): the operator step has no ONLOGON schedule" ;;
esac
case "$AUTOSTART" in
  *wsl.exe*) ok "AC7(b): the operator step names wsl.exe at logon" ;;
  *) bad "AC7(b): the operator step omits wsl.exe" ;;
esac
IDLE=$(row_with_fixit controlplane.wsl2.idletimeout)
case "$IDLE" in
  *instanceIdleTimeout*) ok "AC7(c): the distro key instanceIdleTimeout is the primary step" ;;
  *) bad "AC7(c): no instanceIdleTimeout in $IDLE" ;;
esac
case "$IDLE" in
  *vmIdleTimeout*) ok "AC7(c): vmIdleTimeout is named as the second key" ;;
  *) bad "AC7(c): vmIdleTimeout not named in $IDLE" ;;
esac
case "$IDLE" in
  *'Windows 11'*) ok "AC7(c): vmIdleTimeout is scoped to Windows 11" ;;
  *) bad "AC7(c): the Windows 11 scope is missing in $IDLE" ;;
esac
case "$IDLE" in
  *'-1'*) ok "AC7(c): the -1 disable value is stated" ;;
  *) bad "AC7(c): the -1 disable value is missing" ;;
esac
reset_state
export CP_FAKE_UNAME_R='6.6.87-standard'
export CP_FAKE_LINGER=yes
run_setup
if [ "$(status_of controlplane.wsl2.systemd)" = 'SKIP' ] &&
  [ "$(status_of controlplane.wsl2.autostart)" = 'SKIP' ] &&
  [ "$(status_of controlplane.wsl2.idletimeout)" = 'SKIP' ] && [ "$RC" -eq 0 ]; then
  ok "AC7: on native Linux the three Windows rows are SKIP and the exit code is 0"
else
  bad "AC7 native-Linux skips: $(footer_of)"
fi
if printf '%s\n' "$OUT" | grep -qE '^11 pass / 1 warn / 0 fail / 3 skip$'; then
  ok "AC7: native Linux reaches the all-PASS table (11 pass, 3 skip, the phone off default)"
else
  bad "AC7 native-Linux footer is $(footer_of)"
fi
reset_state

# ---- 10. the probe branches (M11/M12, spec § Q1a) ----------------------------

reset_state
set_journal "{\"run_id\":\"devteam-setup-probe\",\"status\":\"running\",\"terminal\":false,\"owner\":\"host:4242\",\"token\":1,\"stall_limit_s\":108,\"last_heartbeat_ts\":\"$(fmt_ts -20)\"}"
probe_rides
run_setup
if [ "$(status_of controlplane.probe)" = 'WARN' ] && [ "$RC" -eq 0 ] &&
  ! grep -qF -e ' start ' "$AGENT_LOG"; then
  ok "M12: a running probe with a live lease is a WARN row and never a second start"
else
  bad "M12 running-lease: $(status_of controlplane.probe) rc=$RC starts=$(count_lines ' start ' "$AGENT_LOG")"
fi
case "$(row_of controlplane.probe)" in
  *'retry after lease expiry ~108 s'*) ok "M12: the WARN row quotes the lease expiry (~108 s, spec § Q1a)" ;;
  *) bad "M12: the WARN row has no lease line: $(row_of controlplane.probe)" ;;
esac
if [ "$(status_of controlplane.probe.hygiene)" = 'SKIP' ]; then
  ok "AC13: hygiene is SKIPped when this run started no probe"
else
  bad "AC13: hygiene row is $(status_of controlplane.probe.hygiene), expected SKIP"
fi
# BSD-date arm of the same live-lease case (CDT-620 T4 — the three macOS reds).
# On macOS `date` is BSD: `-d` is a Daylight-Savings spec (never a date string)
# and `-j -f FMT INPUT` matches INPUT against FMT literally, so a Z-stripped
# input cannot be dated by a format that ends in a literal Z. An undatable lease
# reads as EXPIRED (SPEC-043 M12 mirrors run.Lease.Expired), which turned this
# WARN into a takeover start: probe PASS, one start, hygiene PASS. The shim
# below is the hermetic macOS `date` (real `date` answers everything else).
BSD_BIN="$SCRATCH/bsd-bin"
mkdir -p "$BSD_BIN"
cat >"$BSD_BIN/date" <<'SHIM'
#!/usr/bin/env bash
# fake BSD/macOS date (CDT-620 T4): -d is a DST spec, -j -f needs a literal
# format match, -r takes seconds since the epoch. Everything else delegates.
# REAL is an absolute path off a fixed list: `command -v -p date` answers from
# $PATH under bash 3.2, which resolves back to this shim and self-execs forever
# (the CDT-620 macOS lane timeout). Epoch output is computed by bsd_epoch below
# rather than by REAL: delegating it made the arm lane-dependent, and the
# ubuntu lane reads the ISO-Z form through GNU `-d` differently from this box.
SELF_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" 2>/dev/null && pwd || true)
REAL=''
for _cand in /bin/date /usr/bin/date /usr/local/bin/date /opt/homebrew/bin/date; do
  [ "$_cand" = "$SELF_DIR/date" ] && continue
  if [ -x "$_cand" ]; then REAL=$_cand; break; fi
done
if [ -z "$REAL" ]; then
  printf 'bsd-date shim: no real date binary found\n' >&2
  exit 127
fi
bsd_epoch() { # bsd_epoch <YYYY-MM-DDTHH:MM:SS[Z]> -> UTC epoch seconds, by
              # days-from-civil in awk. The conversion is computed here so the
              # shim is lane-independent (the format check is the BSD part).
  local ts="${1%Z}" y rest mo d h mi s
  y=${ts%%-*}; rest=${ts#*-}
  mo=${rest%%-*}; rest=${rest#*-}
  d=${rest%%T*}; rest=${rest#*T}
  h=${rest%%:*}; rest=${rest#*:}
  mi=${rest%%:*}; s=${rest##*:}
  awk -v y="$y" -v mo="$mo" -v d="$d" -v h="$h" -v mi="$mi" -v s="$s" '
    function fl(a, b,  q) { q = int(a / b); if (q * b > a) q--; return q }
    BEGIN {
      yy = y - (mo <= 2 ? 1 : 0)
      era = fl(yy, 400)
      yoe = yy - era * 400
      mp = mo + (mo > 2 ? -3 : 9)
      doy = fl(153 * mp + 2, 5) + d - 1
      doe = yoe * 365 + fl(yoe, 4) - fl(yoe, 100) + doy
      printf "%d\n", (era * 146097 + doe - 719468) * 86400 + h * 3600 + mi * 60 + s
    }'
}
BSD_UTC=''
[ "${1:-}" = "-u" ] && { BSD_UTC=1; shift; }
case "${1:-}" in
  -d)
    case "${2:-}" in
      yes | on | 1 | no | off | 0 | summer | winter)
        if [ -n "$BSD_UTC" ]; then exec "$REAL" -u "$@"; fi
        exec "$REAL" "$@" ;;
    esac
    printf 'date: %s: Invalid date/offset argument\n' "${2:-}" >&2
    exit 1 ;;
  -j)
    shift
    [ "${1:-}" = "-f" ] || { printf 'date: illegal option -- j\n' >&2; exit 1; }
    fmt="${2:-}"; inp="${3:-}"; shift 3
    outfmt="${1:-+%s}"
    case "$fmt" in
      '%Y-%m-%dT%H:%M:%SZ')
        case "$inp" in
          [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z) ;;
          *) printf 'date: %s: illegal input format\n' "$inp" >&2; exit 1 ;;
        esac ;;
      '%Y-%m-%dT%H:%M:%S')
        case "$inp" in
          [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]) ;;
          *) printf 'date: %s: illegal input format\n' "$inp" >&2; exit 1 ;;
        esac ;;
      *) printf 'date: unsupported format %s\n' "$fmt" >&2; exit 1 ;;
    esac
    if [ "$outfmt" = '+%s' ]; then
      # UTC seconds computed here, not by the host date: the shim runs on both
      # lanes and only its FORMAT check is BSD-specific (CDT-620 T4).
      printf '%s\n' "$(bsd_epoch "$inp")"
      exit 0
    fi
    if [ -n "$BSD_UTC" ]; then exec "$REAL" -u -j -f "$fmt" "$inp" "$outfmt"; fi
    exec "$REAL" -j -f "$fmt" "$inp" "$outfmt" ;;
  -r)
    shift
    sec="${1:-0}"; outfmt="${2:-+%s}"
    if [ "$outfmt" = '+%s' ]; then
      printf '%s\n' "$sec"
      exit 0
    fi
    if [ -n "$BSD_UTC" ]; then exec "$REAL" -u -r "$sec" "$outfmt"; fi
    exec "$REAL" -r "$sec" "$outfmt" ;;
esac
if [ -n "$BSD_UTC" ]; then exec "$REAL" -u "$@"; fi
exec "$REAL" "$@"
SHIM
chmod +x "$BSD_BIN/date"
reset_state
set_journal "{\"run_id\":\"devteam-setup-probe\",\"status\":\"running\",\"terminal\":false,\"owner\":\"host:4242\",\"token\":1,\"stall_limit_s\":108,\"last_heartbeat_ts\":\"$(fmt_ts -20)\"}"
PATH_SAVE=$PATH
PATH="$BSD_BIN:$PATH"
probe_rides
run_setup
PATH=$PATH_SAVE
if [ "$(status_of controlplane.probe)" = 'WARN' ] && [ "$RC" -eq 0 ] &&
  ! grep -qF -e ' start ' "$AGENT_LOG"; then
  ok "M12 BSD date: a live lease is a WARN under BSD date, never a takeover start"
else
  bad "M12 BSD date running-lease: $(status_of controlplane.probe) rc=$RC starts=$(count_lines ' start ' "$AGENT_LOG")"
fi
case "$(row_of controlplane.probe)" in
  *'retry after lease expiry ~108 s'*) ok "M12 BSD date: the WARN row quotes the lease expiry" ;;
  *) bad "M12 BSD date: the WARN row has no lease line: $(row_of controlplane.probe)" ;;
esac
if [ "$(status_of controlplane.probe.hygiene)" = 'SKIP' ]; then
  ok "AC13 BSD date: hygiene stays SKIPped under BSD date"
else
  bad "AC13 BSD date: hygiene row is $(status_of controlplane.probe.hygiene), expected SKIP"
fi
reset_state
# M12 arm 2: the lease is past last heartbeat + stall_limit_s, so its owner is
# dead — the driver runs exactly one takeover start and the run closes
# (spec § Q1a: the takeover start exits 0 and writes one run, not two).
reset_state
set_journal "{\"run_id\":\"devteam-setup-probe\",\"status\":\"running\",\"terminal\":false,\"owner\":\"host:4242\",\"token\":1,\"stall_limit_s\":108,\"last_heartbeat_ts\":\"$(fmt_ts -600)\"}"
probe_rides
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.probe)" = 'PASS' ] &&
  [ "$(count_lines ' start --run-id' "$AGENT_LOG")" = '1' ]; then
  ok "M12: an expired lease runs exactly one takeover start and the probe completes"
else
  bad "M12 takeover: rc=$RC probe=$(status_of controlplane.probe) starts=$(count_lines ' start --run-id' "$AGENT_LOG") — out: $OUT"
fi
if [ "$(status_of controlplane.probe.lease)" = 'WARN' ] && has 'running the takeover start'; then
  ok "M12: the takeover is reported on its own WARN row (owner, heartbeat, limit)"
else
  bad "M12 takeover row: lease=$(status_of controlplane.probe.lease) — out: $OUT"
fi
if [ "$(status_of controlplane.probe.hygiene)" = 'PASS' ]; then
  ok "AC13: the takeover run gets the hygiene check — this run started the probe"
else
  bad "AC13 takeover hygiene: $(status_of controlplane.probe.hygiene)"
fi
# An undatable heartbeat dates as expired, matching run.Lease.Expired.
reset_state
set_journal '{"run_id":"devteam-setup-probe","status":"running","terminal":false,"owner":"host:4242","token":1,"stall_limit_s":108,"last_heartbeat_ts":"not-a-timestamp"}'
probe_rides
run_setup
if [ "$(count_lines ' start --run-id' "$AGENT_LOG")" = '1' ] &&
  [ "$(status_of controlplane.probe)" = 'PASS' ]; then
  ok "M12: an undatable lease dates as expired (run.Lease.Expired) and takes the run over"
else
  bad "M12 undatable lease: probe=$(status_of controlplane.probe) starts=$(count_lines ' start --run-id' "$AGENT_LOG")"
fi
reset_state
set_journal '{"run_id":"devteam-setup-probe","status":"failed","terminal":true,"failure":{"reason":"spawn_failed"}}'
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.probe)" = 'FAIL' ]; then
  ok "M12: a terminal run in a non-completed state is a FAIL row (exit 2)"
else
  bad "M12 terminal-failed: rc=$RC probe=$(status_of controlplane.probe)"
fi
if ! grep -qF -e ' start ' "$AGENT_LOG"; then
  ok "M12: a terminal id skips start — the recorded outcome is reported (spec § Q1)"
else
  bad "M12: start ran against a terminal id"
fi
reset_state
export CP_FAKE_NA_START_FAIL=lease
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.probe)" = 'FAIL' ] &&
  has 'lease held by another owner' && [ "$(status_of controlplane.probe.fix)" = 'WARN' ]; then
  ok "spec § Q1a: a start refusal is FAIL with the refusal text and the never-stop advisory"
else
  bad "Q1a start-refusal: rc=$RC probe=$(status_of controlplane.probe) — out: $OUT"
fi
export CP_FAKE_NA_START_FAIL=''
reset_state
export CP_FAKE_NA_PIDFILE=live
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.probe.hygiene)" = 'FAIL' ]; then
  ok "AC13: a live runner pidfile after start is a FAIL row (exit 2)"
else
  bad "AC13 live-pidfile: rc=$RC hygiene=$(status_of controlplane.probe.hygiene)"
fi
# A pid the suite started and reaped: the pidfile is stale, so the row is WARN.
true &
DEADS=$!
wait "$DEADS" 2>/dev/null || true
reset_state
export CP_FAKE_NA_PIDFILE=dead CP_FAKE_NA_PIDFILE_PID="$DEADS"
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.probe.hygiene)" = 'WARN' ]; then
  ok "AC13: a stale pidfile (dead pid) is a WARN, not a FAIL"
else
  bad "AC13 dead-pidfile: rc=$RC hygiene=$(status_of controlplane.probe.hygiene)"
fi
export CP_FAKE_NA_PIDFILE=none CP_FAKE_NA_PIDFILE_PID="$LIVED"
reset_state
export CP_FAKE_DOCKER_PS="agent-$PROBE_ID-idle"
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.probe.hygiene)" = 'FAIL' ]; then
  ok "M11: a leftover container named for the probe run is a FAIL row"
else
  bad "M11 leftover-container: rc=$RC hygiene=$(status_of controlplane.probe.hygiene)"
fi
export CP_FAKE_DOCKER_PS=''
reset_state
export CP_FAKE_DOCKER_PS_FAIL=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.probe.hygiene)" = 'WARN' ]; then
  ok "M11: an unreadable docker ps is a WARN (the container set is unverifiable)"
else
  bad "M11 docker-ps-fail: rc=$RC hygiene=$(status_of controlplane.probe.hygiene)"
fi
export CP_FAKE_DOCKER_PS_FAIL=0
reset_state
export CP_FAKE_JOURNAL_ERR=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.probe)" = 'FAIL' ] && has 'disk full'; then
  ok "M11: an unreadable journal state is FAIL with the CLI's own reason, never a guess"
else
  bad "M11 journal-error: rc=$RC probe=$(status_of controlplane.probe) — out: $OUT"
fi
export CP_FAKE_JOURNAL_ERR=0
reset_state
# No jq on PATH: the awk state parser carries the M12 branch.
if command -v jq >/dev/null 2>&1; then
  export PATH="$NO_JQ:$PATH"
  export PATH_NOJQ_TEST=1
  run_setup
  if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.probe)" = 'PASS' ]; then
    ok "M12: the journal state parses without jq (awk fallback path)"
  else
    bad "M12 awk fallback: rc=$RC probe=$(status_of controlplane.probe) — out: $OUT"
  fi
  PATH=${PATH#"$NO_JQ":}
  unset PATH_NOJQ_TEST
else
  ok "M12 awk fallback: skipped, jq is absent on this host (the fallback ran above)"
fi
reset_state

# ---- 11. the M11 runner override (D2) and the real ExecStart target (M5) -----

reset_state
mkdir -p "$(dirname -- "$NODE_JSON")"
printf '{"runner":"container"}\n' >"$NODE_JSON"
NODE_JSON_SUM=$(cksum "$NODE_JSON" | awk '{print $2"-"$3}')
run_setup
if [ "$RC" -eq 0 ] &&
  grep -F -e "start --run-id $PROBE_ID" "$AGENT_LOG" | grep -qF -e '[DEVTEAM_RUNNER=container]'; then
  ok "M11/D2: a node.json selection rides the start child as DEVTEAM_RUNNER=container"
else
  bad "M11/D2 node.json: rc=$RC agent=$(tr '\n' '|' <"$AGENT_LOG")"
fi
if [ "$(cksum "$NODE_JSON" | awk '{print $2"-"$3}')" = "$NODE_JSON_SUM" ]; then
  ok "M11/D2: node.json is byte-identical after the probe (read-only, AC6)"
else
  bad "M11/D2: the probe wrote node.json — SPEC-043 MUST NOT"
fi
case "$(row_of controlplane.runner)" in
  *'runner=container'*) ok "AC6: the runner row reports the resolved node.json selection" ;;
  *) bad "AC6 runner row on a container node: $(row_of controlplane.runner)" ;;
esac
reset_state
export DEVTEAM_RUNNER=container
run_setup
if [ "$RC" -eq 0 ] &&
  grep -F -e "start --run-id $PROBE_ID" "$AGENT_LOG" | grep -qF -e '[DEVTEAM_RUNNER=container]'; then
  ok "M11/D2: an operator's \$DEVTEAM_RUNNER selection rides the start child unchanged"
else
  bad "M11/D2 env: rc=$RC agent=$(tr '\n' '|' <"$AGENT_LOG")"
fi
reset_state

# The shipped unit, executed: the fake systemctl expands %h and execs the
# ExecStart argv of the installed binary, so the M5 template is proven in the
# shape systemd runs it (the T7 real-node blind spot).
: >"$EXEC_LOG"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_SYSTEMCTL_EXEC=1 CP_FAKE_EXEC_RC=0
run_setup
if [ "$RC" -eq 0 ]; then
  ok "M5 acceptance: installing and enabling runs the ExecStart target, rc 0"
else
  bad "M5 acceptance: rc=$RC — out: $OUT"
fi
if grep -qF -e "$BC --addr 127.0.0.1:8090" "$EXEC_LOG"; then
  ok "M5 acceptance: ExecStart ran %h/.local/bin/chiefd --addr 127.0.0.1:8090 (loopback)"
else
  bad "M5 acceptance: ExecStart argv is wrong: $(tr '\n' '|' <"$EXEC_LOG")"
fi
if grep -qF -e 'execstart dev-team-chiefd.service rc=0' "$EXEC_LOG"; then
  ok "M5 acceptance: the chiefd target exits clean under the manager (AC1)"
else
  bad "M5 acceptance: no clean ExecStart record: $(tr '\n' '|' <"$EXEC_LOG")"
fi
if [ "$(status_of controlplane.units.chiefd)" = 'PASS' ] &&
  [ "$(status_of controlplane.node-agent)" = 'PASS' ]; then
  ok "M6: the chiefd unit row and the node-agent binary row both PASS (AC1)"
else
  bad "M6 rows: chiefd=$(status_of controlplane.units.chiefd) node-agent=$(status_of controlplane.node-agent)"
fi
if ! grep -qF -e 'node-agent' "$EXEC_LOG"; then
  ok "M5 acceptance: nothing ran a node-agent ExecStart — the agent has no unit"
else
  bad "a node-agent ExecStart ran: $(tr '\n' '|' <"$EXEC_LOG")"
fi
reset_state
: >"$EXEC_LOG"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_SYSTEMCTL_EXEC=1 CP_FAKE_EXEC_RC=64
run_setup
if [ "$RC" -eq 2 ] && has 'enable --now FAILED'; then
  ok "AC12: an ExecStart target that exits at once is a FAIL, not a PASS table (the T7 P0)"
else
  bad "the dying-ExecStart shape returned rc=$RC — out: $OUT"
fi
reset_state

# ---- 11b. the CDT-666 service-env rows (served journal, stamped PATH) --------
# An unstamped unit serves an empty journal beside the project's and refuses
# every spawn (`exec: "grok": executable file not found in $PATH`) — the
# CDT-659 validation shape. These two rows prove the stamp landed.

reset_state
mkdir -p "$(dirname -- "$NODE_JSON")"
printf '{"runner":"native","command":"grok"}\n' >"$NODE_JSON"
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.journal)" = 'PASS' ]; then
  ok "CDT-666: the served board names the probe run, so chiefd serves the project's journal (PASS)"
else
  bad "CDT-666 served-journal row: $(status_of controlplane.chiefd.journal) rc=$RC — $(row_of controlplane.chiefd.journal)"
fi
if row_of controlplane.chiefd.journal | grep -qF -e "$JOURNAL"; then
  ok "CDT-666: the served-journal row names the project journal path it proved ($JOURNAL)"
else
  bad "CDT-666 served-journal row names no journal path: $(row_of controlplane.chiefd.journal)"
fi
if [ "$(status_of controlplane.chiefd.env)" = 'PASS' ] &&
  row_of controlplane.chiefd.env | grep -qF -e "$HOME/.grok/bin" &&
  row_of controlplane.chiefd.env | grep -qF -e "$HOME/.grok/bin/grok"; then
  ok "CDT-666: the service env carries the stamped PATH and the host CLI resolves in it (PASS)"
else
  bad "CDT-666 service-env row: $(status_of controlplane.chiefd.env) — $(row_of controlplane.chiefd.env)"
fi
reset_state
export CP_FAKE_SHOW_EMPTY=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.env)" = 'FAIL' ]; then
  ok "CDT-666: a service env with no stamp is a FAIL row and exit 2 (the pre-fix node)"
else
  bad "CDT-666 unstamped: rc=$RC env=$(status_of controlplane.chiefd.env)"
fi
if row_with_fixit controlplane.chiefd.env | grep -qF -e 'DEVTEAM_MROOT'; then
  ok "CDT-666: the unstamped fix-it names the DEVTEAM_MROOT stamp"
else
  bad "CDT-666 unstamped fix-it: $(row_with_fixit controlplane.chiefd.env)"
fi
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.env)" = 'WARN' ]; then
  ok "CDT-666: --status reads the unstamped env as WARN, never FAIL (the service is opt-in)"
else
  bad "CDT-666 unstamped --status: rc=$RC env=$(status_of controlplane.chiefd.env)"
fi
reset_state
printf 'no rows here\n' >"$SCRATCH/foreign-run.db"
export CP_FAKE_CHIEF_DB="$SCRATCH/foreign-run.db"
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.journal)" = 'FAIL' ]; then
  ok "CDT-666: a board with no project run row is a FAIL row and exit 2 (chiefd resolved the wrong MROOT)"
else
  bad "CDT-666 foreign journal: rc=$RC journal=$(status_of controlplane.chiefd.journal)"
fi
if row_with_fixit controlplane.chiefd.journal | grep -qF -e "DEVTEAM_MROOT=$CHECKOUT"; then
  ok "CDT-666: the served-journal fix-it names the stamp the unit must carry"
else
  bad "CDT-666 served-journal fix-it: $(row_with_fixit controlplane.chiefd.journal)"
fi
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.journal)" = 'WARN' ]; then
  ok "CDT-666: --status reads a foreign served journal as WARN with the fix line"
else
  bad "CDT-666 foreign journal --status: rc=$RC journal=$(status_of controlplane.chiefd.journal)"
fi
reset_state
mkdir -p "$(dirname -- "$NODE_JSON")"
printf '{"runner":"native","command":"nosuchcli-666"}\n' >"$NODE_JSON"
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.env)" = 'FAIL' ] &&
  row_of controlplane.chiefd.env | grep -qF -e 'nosuchcli-666'; then
  ok "CDT-666: a host CLI the stamped PATH cannot resolve is a FAIL row that names it"
else
  bad "CDT-666 missing CLI: rc=$RC env=$(status_of controlplane.chiefd.env) row=$(row_of controlplane.chiefd.env)"
fi
reset_state
OUT=$(printf 's\n' | CP_ASSUME_TTY=1 bash "$SETUP" 2>&1); RC=$?
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.journal)" = 'SKIP' ] &&
  [ "$(status_of controlplane.chiefd.env)" = 'SKIP' ]; then
  ok "CDT-666: the operator skip answer records SKIP for both service-env rows (SPEC-043 M10)"
else
  bad "CDT-666 skip path: rc=$RC journal=$(status_of controlplane.chiefd.journal) env=$(status_of controlplane.chiefd.env)"
fi
reset_state

# ---- 11c. the CDT-670 chiefd currency row (AC3) ------------------------------
# The install restarts a unit whose binary it replaced (AC1). This row proves
# the running process IS the installed binary: the process start time must not
# predate the binary's mtime. An unreadable read is never a FAIL.

reset_state
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.currency)" = 'PASS' ]; then
  ok "CDT-670 AC3: a process that started after the binary write is a PASS row"
else
  bad "CDT-670 AC3 current: rc=$RC currency=$(status_of controlplane.chiefd.currency) row=$(row_of controlplane.chiefd.currency)"
fi
reset_state
export CP_FAKE_START_TS=-86400
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.currency)" = 'FAIL' ]; then
  ok "CDT-670 AC3: a process older than the installed binary is a FAIL row and exit 2"
else
  bad "CDT-670 AC3 stale: rc=$RC currency=$(status_of controlplane.chiefd.currency)"
fi
if row_with_fixit controlplane.chiefd.currency | grep -qF -e 'systemctl --user restart dev-team-chiefd.service'; then
  ok "CDT-670 AC3: the stale row names the exact restart command"
else
  bad "CDT-670 AC3 stale fix-it: $(row_with_fixit controlplane.chiefd.currency)"
fi
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.currency)" = 'WARN' ]; then
  ok "CDT-670 AC3: --status reads a stale process as WARN, never FAIL (the service is opt-in)"
else
  bad "CDT-670 AC3 stale --status: rc=$RC currency=$(status_of controlplane.chiefd.currency)"
fi
reset_state
for _shape in empty garbage none; do
  export CP_FAKE_START_TS=$_shape
  run_setup
  if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.currency)" = 'WARN' ]; then
    ok "CDT-670 AC3: an unreadable start timestamp ($_shape) is WARN, never a spurious FAIL"
  else
    bad "CDT-670 AC3 unreadable ($_shape): rc=$RC currency=$(status_of controlplane.chiefd.currency) row=$(row_of controlplane.chiefd.currency)"
  fi
done
reset_state

# ---- 11d. the CDT-678 served-version display on the currency row (AC2) -------
# The verdict stays the CDT-670 AC3 start-vs-mtime rule; the detail additionally
# names the version + commit the running chiefd answers on its /v1/version verb.
# SPEC-044 CDT-831 AC5 changed the failure path: an active chiefd that answers no
# version is the row's own health signal, so the unreadable read is a FAIL.

reset_state
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.currency)" = 'PASS' ] &&
  row_of controlplane.chiefd.currency | grep -qF -e 'it serves version 0.4.0 commit abc1234'; then
  ok "CDT-678 AC2: the currency row names the version + commit the running chiefd serves"
else
  bad "CDT-678 AC2 served version: rc=$RC currency=$(status_of controlplane.chiefd.currency) row=$(row_of controlplane.chiefd.currency)"
fi
if grep -qF -e 'http://127.0.0.1:8090/v1/version' "$CURL_LOG"; then
  ok "CDT-678 AC2: the read is the /v1/version verb of the loopback API"
else
  bad "CDT-678 AC2 read target: $(tr '\n' '|' <"$CURL_LOG")"
fi
reset_state
export CP_FAKE_CHIEF_VERSION='dev' CP_FAKE_CHIEF_COMMIT=''
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.currency)" = 'PASS' ] &&
  row_of controlplane.chiefd.currency | grep -qF -e 'it serves version dev commit unstamped'; then
  ok "CDT-678 AC1/AC2: an unstamped chiefd is named as dev with no commit"
else
  bad "CDT-678 unstamped: rc=$RC currency=$(status_of controlplane.chiefd.currency) row=$(row_of controlplane.chiefd.currency)"
fi
for _shape in failed no-field; do
  reset_state
  if [ "$_shape" = 'failed' ]; then
    export CP_FAKE_VERSION_FAIL=1
  else
    export CP_FAKE_VERSION_NO_FIELD=1
  fi
  run_setup
  if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.currency)" = 'FAIL' ] &&
    row_of controlplane.chiefd.currency | grep -qF -e 'the served version is unreadable'; then
    ok "CDT-831 AC5: an unreadable served version ($_shape) FAILs the currency row (exit 2)"
  else
    bad "CDT-831 AC5 unreadable served version ($_shape): rc=$RC currency=$(status_of controlplane.chiefd.currency) row=$(row_of controlplane.chiefd.currency)"
  fi
  if run_setup --status && [ "$(status_of controlplane.chiefd.currency)" = 'WARN' ]; then
    ok "CDT-831 AC5: --status reads the same unreadable served version as WARN ($_shape)"
  else
    bad "CDT-831 AC5 --status served version ($_shape): rc=$RC currency=$(status_of controlplane.chiefd.currency)"
  fi
done
reset_state
export CP_FAKE_START_TS=-86400 CP_FAKE_VERSION_FAIL=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.currency)" = 'FAIL' ] &&
  row_of controlplane.chiefd.currency | grep -qF -e 'superseded binary; the served version is unreadable' &&
  row_of controlplane.chiefd.currency | grep -qF -e 'started before the installed binary'; then
  ok "CDT-678 AC2: a failed version read does not soften the stale FAIL verdict (rc 2)"
else
  bad "CDT-678 AC2 stale: rc=$RC currency=$(status_of controlplane.chiefd.currency) row=$(row_of controlplane.chiefd.currency)"
fi
reset_state

# ---- 11e. the upgrade ride (SPEC-044 CDT-829 AC3/AC4) ------------------------
#
# A run rides a chiefd restart on its shim (control-plane/shim — a process
# supervisor, not the glossary's Deprecation-stub alias). These cases prove the
# installer's half: it snapshots the runs chiefd serves, waits bounded for each
# to ride again, says so on `controlplane.chiefd.ride`, and rolls the binary
# back on a FAIL (`controlplane.chiefd.rollback`) with the run riding that
# restart too. The shim socket fixture is a file at the AC7 store path.

RIDE_ID='CDT-829-ride'
RIDE_SOCK="$CHECKOUT/.claude/runs/shim/$RIDE_ID/shim.sock"

ride_run() { # ride_run — put a live run on the chiefd board
  printf 'journal row: devteam-setup-probe run_started\njournal row: devteam-setup-probe run_completed\njournal row: %s run_started\n' "$RIDE_ID" >"$JOURNAL"
  cp -- "$JOURNAL" "$SCRATCH/journal.copy"
  set_run_journal "$RIDE_ID" "{\"run_id\":\"$RIDE_ID\",\"status\":\"running\",\"terminal\":false,\"owner\":\"host:1\",\"token\":1,\"stall_limit_s\":108,\"last_heartbeat_ts\":\"$(fmt_ts -20)\"}"
}

ride_socket() { # ride_socket — the run's shim is live at the AC7 store path
  mkdir -p "$(dirname -- "$RIDE_SOCK")"
  : >"$RIDE_SOCK"
}

# The 2026-12-14 21:26Z incident ran TWO live runs through the upgrade (CDT-830
# and CDT-742). These pair fixtures put both on the board, each with its own
# journal rows, adoption road, and shim socket (SPEC-044 CDT-832 AC2).
RIDE2_ID='CDT-832-second'

ride_pair() { # ride_pair — two live runs on the served board
  printf 'journal row: devteam-setup-probe run_started\njournal row: devteam-setup-probe run_completed\njournal row: %s run_started\njournal row: %s run_started\n' \
    "$RIDE_ID" "$RIDE2_ID" >"$JOURNAL"
  cp -- "$JOURNAL" "$SCRATCH/journal.copy"
  set_run_journal "$RIDE_ID" "{\"run_id\":\"$RIDE_ID\",\"status\":\"running\",\"terminal\":false,\"owner\":\"host:1\",\"token\":1,\"stall_limit_s\":108,\"last_heartbeat_ts\":\"$(fmt_ts -20)\"}"
  set_run_journal "$RIDE2_ID" "{\"run_id\":\"$RIDE2_ID\",\"status\":\"claimed\",\"terminal\":false,\"owner\":\"host:2\",\"token\":1,\"stall_limit_s\":108,\"last_heartbeat_ts\":\"$(fmt_ts -20)\"}"
}

ride_pair_events() { # ride_pair_events — both runs carry rows into the restart
  local rid host
  for rid in "$RIDE_ID" "$RIDE2_ID"; do
    host='claude'
    [ "$rid" = "$RIDE2_ID" ] && host='omp'
    printf '%s\n' \
      "{\"seq\":1,\"ts\":\"2026-12-14T09:00:00Z\",\"run_id\":\"$rid\",\"kind\":\"run_claimed\",\"payload\":{\"workflow\":\"orchestrate\",\"model\":\"sonnet\"}}" \
      "{\"seq\":2,\"ts\":\"2026-12-14T09:00:01Z\",\"run_id\":\"$rid\",\"kind\":\"run_started\",\"payload\":{\"model\":\"sonnet\"}}" \
      "{\"seq\":3,\"ts\":\"2026-12-14T09:00:02Z\",\"run_id\":\"$rid\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.start\",\"intent\":{\"command\":\"/usr/local/bin/$host\",\"attempt\":1}},\"idempotency_key\":\"agent:start:$rid#1\"}" \
      >"$RIDE_EVENTS.$rid"
    printf '%s\n' \
      "{\"seq\":4,\"ts\":\"2026-12-14T09:01:00Z\",\"run_id\":\"$rid\",\"kind\":\"lease_acquired\",\"payload\":{\"owner\":\"node-agent-77\",\"token\":2,\"reason\":\"takeover\"}}" \
      "{\"seq\":5,\"ts\":\"2026-12-14T09:01:01Z\",\"run_id\":\"$rid\",\"kind\":\"stint_started\",\"payload\":{\"stint\":2,\"label\":\"adopted attempt 1\"}}" \
      >"$RIDE_EVENTS.$rid.after"
    mkdir -p "$(dirname -- "$CHECKOUT/.claude/runs/shim/$rid/shim.sock")"
    : >"$CHECKOUT/.claude/runs/shim/$rid/shim.sock"
  done
}

# CDT-832 AC2, the upgrade direction: two live runs ride one upgrade. Both are
# adopted through their shims, neither takes a new attempt, and the ride row
# names both.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_pair
ride_pair_events
export CP_FAKE_EXECUTABLE=1
: >"$SYSTEMCTL_LOG"
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: adopted through its shim, no new attempt" &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE2_ID: adopted through its shim, no new attempt"; then
  ok "CDT-832 AC2: both runs that rode in ride out of the upgrade — the ride row names both adoptions (rc 0)"
else
  bad "CDT-832 AC2 pair upgrade: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# CDT-832 AC2, the rollback direction: the verify table FAILs, the rollback
# restarts chiefd a second time, and both runs — on shims the new chiefd spawned
# — ride that restart too.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
cp -- "$BC" "$SCRATCH/chiefd-previous"
ride_pair
ride_pair_events
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400
: >"$SYSTEMCTL_LOG"
run_setup
restarts=$(grep -c -e 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG" 2>/dev/null || true)
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e "$RIDE_ID adopted" &&
  row_of controlplane.chiefd.rollback | grep -qF -e "$RIDE2_ID adopted" &&
  [ "$restarts" = '2' ]; then
  ok "CDT-832 AC2: the rollback restart rides BOTH runs through the second restart and names them (exit 2)"
else
  bad "CDT-832 AC2 pair rollback: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) restarts=$restarts row=$(row_of controlplane.chiefd.rollback)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# The AC3 discriminator is the journal, not the socket: the rows a run carried
# into the restart are the baseline, and the rows the restarted chiefd writes
# name its road. The fake systemctl lands the `.after` rows on the restart.
ride_events() { # ride_events — the rows the run carried into the restart
  printf '%s\n' \
    "{\"seq\":1,\"ts\":\"2026-12-14T09:00:00Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"run_claimed\",\"payload\":{\"workflow\":\"orchestrate\",\"model\":\"sonnet\"}}" \
    "{\"seq\":2,\"ts\":\"2026-12-14T09:00:01Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"run_started\",\"payload\":{\"model\":\"sonnet\"}}" \
    "{\"seq\":3,\"ts\":\"2026-12-14T09:00:02Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.start\",\"intent\":{\"command\":\"/usr/local/bin/claude\",\"attempt\":1}},\"idempotency_key\":\"agent:start:$RIDE_ID#1\"}" \
    >"$RIDE_EVENTS.$RIDE_ID"
}

ride_session_row() { # ride_session_row — prove the halted run already had a session
  printf '%s\n' \
    "{\"seq\":4,\"ts\":\"2026-12-14T09:00:03Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.session\",\"intent\":{\"session_id\":\"sess-889\",\"attempt\":1}},\"idempotency_key\":\"agent:session:$RIDE_ID#1\"}" \
    >>"$RIDE_EVENTS.$RIDE_ID"
}

ride_road() { # ride_road adopted|fallback — the rows the restarted chiefd writes
  case "$1" in
    adopted)
      printf '%s\n' \
        "{\"seq\":4,\"ts\":\"2026-12-14T09:01:00Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"lease_acquired\",\"payload\":{\"owner\":\"node-agent-77\",\"token\":2,\"reason\":\"takeover\"}}" \
        "{\"seq\":5,\"ts\":\"2026-12-14T09:01:01Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"stint_started\",\"payload\":{\"stint\":2,\"label\":\"adopted attempt 1\"}}" \
        >"$RIDE_EVENTS.$RIDE_ID.after"
      ;;
    fallback)
      printf '%s\n' \
        "{\"seq\":4,\"ts\":\"2026-12-14T09:01:00Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"lease_acquired\",\"payload\":{\"owner\":\"node-agent-77\",\"token\":2,\"reason\":\"takeover\"}}" \
        "{\"seq\":5,\"ts\":\"2026-12-14T09:01:01Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.kill\",\"intent\":{\"pid\":4242}},\"idempotency_key\":\"agent:stop:$RIDE_ID#1\"}" \
        "{\"seq\":6,\"ts\":\"2026-12-14T09:01:02Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.start\",\"intent\":{\"command\":\"/usr/local/bin/claude\",\"attempt\":2}},\"idempotency_key\":\"agent:start:$RIDE_ID#2\"}" \
        "{\"seq\":7,\"ts\":\"2026-12-14T09:01:03Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"stint_started\",\"payload\":{\"stint\":2,\"label\":\"plan\"}}" \
        >"$RIDE_EVENTS.$RIDE_ID.after"
      ;;
    reloaded)
      # SPEC-044 CDT-889 AC3: no live shim answered, so the takeover reloaded
      # the journaled session — a new spawn on the `session/load` route and the
      # resume's `agent.continue` pair, the pair that route alone writes.
      printf '%s\n' \
        "{\"seq\":4,\"ts\":\"2026-12-14T09:01:00Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"lease_acquired\",\"payload\":{\"owner\":\"node-agent-77\",\"token\":2,\"reason\":\"takeover\"}}" \
        "{\"seq\":5,\"ts\":\"2026-12-14T09:01:01Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.start\",\"intent\":{\"command\":\"/usr/local/bin/grok\",\"attempt\":2}},\"idempotency_key\":\"agent:start:$RIDE_ID#2\"}" \
        "{\"seq\":6,\"ts\":\"2026-12-14T09:01:02Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"side_effect\",\"payload\":{\"effect\":\"agent.continue\",\"intent\":{\"prompt\":\"Carry on\",\"session_id\":\"sess-889\",\"attempt\":2}},\"idempotency_key\":\"agent:continue:$RIDE_ID#2\"}" \
        "{\"seq\":7,\"ts\":\"2026-12-14T09:01:03Z\",\"run_id\":\"$RIDE_ID\",\"kind\":\"stint_started\",\"payload\":{\"stint\":2,\"label\":\"plan\"}}" \
        >"$RIDE_EVENTS.$RIDE_ID.after"
      ;;
  esac
}

# An upgrade is a chiefd binary with new bytes: CP_FAKE_EXECUTABLE=1 makes the
# build fake write an executable chiefd, which is what makes cp_install replace
# the binary and restart the unit (CDT-670 AC1).
reset_state
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: adopted through its shim, no new attempt"; then
  ok "CDT-829 AC3: the run that rode in rides out — the ride row is PASS and names the adoption (rc 0)"
else
  bad "CDT-829 AC3 adopted: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
if [ -z "$(row_of controlplane.chiefd.rollback)" ]; then
  ok "CDT-829 AC4: a verify table with no FAIL row runs no rollback"
else
  bad "CDT-829 AC4: a clean verify produced a rollback row: $(row_of controlplane.chiefd.rollback)"
fi
if [ "$(status_of controlplane.chiefd.currency)" = 'PASS' ] && journal_intact; then
  ok "CDT-829 AC3: the restart left the unit current and the run journal untouched"
else
  bad "CDT-829 AC3 side effects: currency=$(status_of controlplane.chiefd.currency) journal_intact=$(journal_intact && echo yes || echo no)"
fi
reset_state

# AC3, the first rollout: the run was spawned by a chiefd with no shims, so the
# takeover re-spawns it — the row says the CDT-660 re-spawn carries it and stays
# WARN. The re-spawned attempt is spawned by the shim-capable chiefd, so its
# socket binds inside the ride window: the socket is present and the journal is
# what names the road.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road fallback
ride_socket
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'WARN' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'fallback: re-spawn (no shim)'; then
  ok "CDT-829 AC3: a run with no shim is a WARN that names the fallback, exit 0 (first rollout)"
else
  bad "CDT-829 AC3 fallback: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC3, the bound: a run the new chiefd never adopts names no road in the journal
# and is a FAIL after CP_RIDE_WAIT. The run is `running` at the snapshot — an
# active state is what makes it a rider (SPEC-044 CDT-831 AC4).
export CP_RIDE_WAIT=2 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
printf '{"run_id":"%s","status":"halted","terminal":false,"owner":"host:1","token":1,"stall_limit_s":108,"last_heartbeat_ts":"%s"}\n' \
  "$RIDE_ID" "$(fmt_ts -20)" >"$JOURNAL_STATE.$RIDE_ID"
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'no run was riding before the restart'; then
  ok "CDT-831 AC4: a run that was not active at the snapshot is not in the ride set (the row says nothing was riding)"
else
  bad "CDT-831 AC4 non-active run: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state
export CP_RIDE_WAIT=2 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'are not riding 2 s after it' &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e \
    "$CHECKOUT/control-plane/dist/journalctl read --run-id" &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e \
    'the road is the `adopted attempt N` stint label' &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e \
    'systemctl --user restart $(cp_unit_name chiefd)'; then
  ok "CDT-829 AC3: a run left unadopted past the bound is a FAIL row and exit 2, and the fix-it names this build's CLI, the road, and the restart"
else
  bad "CDT-829 AC3 timeout: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_with_fixit controlplane.chiefd.ride)"
fi
reset_state

# ---- SPEC-044 CDT-889 AC3: every pre-restart active run is named ------------
#
# The ride set is enumerated from the run journal itself (`journalctl list`), so
# a run the board never showed is named, a snapshot read that fails is recorded
# as unreadable and FAILs the row, and "no run was riding" prints only for a
# readable snapshot with no active run.

# AC3: the journal's enumeration is what names the riders, and a row that PASSes
# says so in the AC's words.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'rode through the restart on their shims' &&
  grep -qF -e "$CHECKOUT/control-plane/dist/journalctl list" "$JOURNAL_LOG"; then
  ok "CDT-889 AC3: the ride set is enumerated from the journal (journalctl list ran) and the rode-through run is named (rc 0)"
else
  bad "CDT-889 AC3 rode through: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride) list=$(grep -c -e 'journalctl list' "$JOURNAL_LOG" 2>/dev/null || echo 0)"
fi
reset_state

# AC3: the enumeration read fails while a run is active. The row FAILs naming the
# unreadable read, names the run the board read could still see, and never
# prints "no run was riding".
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_LIST_ERR=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'pre-restart snapshot is unreadable' &&
  row_of controlplane.chiefd.ride | grep -qF -e 'journalctl list' &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID" &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'no run was riding'; then
  ok "CDT-889 AC3: an unreadable snapshot with an active run FAILs naming the read — never 'no run was riding' (exit 2)"
else
  bad "CDT-889 AC3 unreadable snapshot: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC3: the journal read is the authority. A run whose state fixture says
# `running` is out of the ride set when the journal's own enumeration is empty,
# and the readable empty set is the one shape that prints "no run was riding".
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
: >"$CP_FAKE_LIST_FILE"
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'no run was riding before the restart'; then
  ok "CDT-889 AC3: a readable, empty journal enumeration is the only shape that prints 'no run was riding'"
else
  bad "CDT-889 AC3 readable empty snapshot: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC3, the fresh node: the install runs on a node whose run journal does not
# exist yet. `journalctl list` on an absent journal is a readable empty read
# (control-plane/cmd/journalctl — TestListOnAnEmptyJournalIsReadable), so the row
# PASSes "no run was riding" — a clean install is never a FAIL for a journal no
# run has written yet.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
rm -f -- "$JOURNAL"
export CP_FAKE_EXECUTABLE=1
run_setup
# The exit code of a journal-less node belongs to the rows that need a journal to
# answer (the probe run's read), never to the ride row — AC3 asks only that the
# ride row reads the empty journal as empty.
if [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'no run was riding before the restart' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'snapshot is unreadable'; then
  ok "CDT-889 AC3: a fresh node with no run.db is a readable empty snapshot — PASS 'no run was riding'"
else
  bad "CDT-889 AC3 fresh node: rc=$RC ride=$(status_of controlplane.chiefd.ride) probe=$(status_of controlplane.probe) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC3, the board fallback's half-read: the journal enumeration fails and a run's
# OWN state read fails with it. The row names both reads — the board detail never
# claims it named every run it could when a run it listed answered nothing.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_LIST_ERR=1 CP_FAKE_JOURNAL_ERR=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'pre-restart snapshot is unreadable' &&
  row_of controlplane.chiefd.ride | grep -qF -e 'state read failed with it' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'no run was riding'; then
  ok "CDT-889 AC3: a board fallback whose per-run state read failed names that read too (exit 2)"
else
  bad "CDT-889 AC3 board half-read: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC3: no live shim answered, so the takeover reloaded the journaled session
# over session/load — the row names the reload and WARNs.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road reloaded
ride_socket
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'WARN' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: reloaded:" &&
  row_of controlplane.chiefd.ride | grep -qF -e 'session/load'; then
  ok "CDT-889 AC3: a run whose journaled session reloaded over session/load is a WARN that names the reload (rc 0)"
else
  bad "CDT-889 AC3 reloaded: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC3: a rider the ride window halted is named with its halt reason and FAILs.
# `handshake_failed` — an expired reload bound — is the shape the CDT-860 ladder
# picks up on its own, and the fix-it says so. The fixture is the exact shape
# `journalctl read --state` marshals from journal.State: the status is the bare
# word `halted` and the reason rides in the nested `halt` object — the
# `halted:<reason>` suffix is Go-side State.Name() and never a JSON field
# (control-plane/journal/state.go).
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_session_row
ride_socket
printf '{"run_id":"%s","status":"halted","terminal":false,"owner":"host:1","token":1,"stall_limit_s":108,"last_heartbeat_ts":"%s","halt":{"reason":"handshake_failed","detail":"the session/load reload expired its bound","retry_budget":2,"retry_remaining":2,"ts":"%s","seq":4}}\n' \
  "$RIDE_ID" "$(fmt_ts -5)" "$(fmt_ts -1)" >"$JOURNAL_STATE.$RIDE_ID.after"
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: halted: handshake_failed" &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e 'handshake_failed'; then
  ok "CDT-889 AC3: a run halted inside the ride window is a FAIL that names its halt reason (exit 2)"
else
  bad "CDT-889 AC3 halted run: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_with_fixit controlplane.chiefd.ride)"
fi
reset_state

# SPEC-070 CDT-957 AC6: the same halt without an agent.session row is a named
# WARN. Every other verify row passes, the new binary stands, and no rollback
# row is emitted; the session-bearing fixture above remains the FAIL/rollback
# shape.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
cp -- "$BC" "$SCRATCH/chiefd-before-upgrade"
ride_run
ride_events
ride_socket
printf '{"run_id":"%s","status":"halted","terminal":false,"owner":"host:1","token":1,"stall_limit_s":108,"last_heartbeat_ts":"%s","halt":{"reason":"handshake_failed","detail":"no captured session id within 2m0s: the host never answered the client handshake","retry_budget":1,"retry_remaining":1,"ts":"%s","seq":4}}\n' \
  "$RIDE_ID" "$(fmt_ts -5)" "$(fmt_ts -1)" >"$JOURNAL_STATE.$RIDE_ID.after"
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'WARN' ] &&
  [ "$(status_of controlplane.chiefd.currency)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: halted: handshake_failed" &&
  row_of controlplane.chiefd.ride | grep -qF -e 'never had a session' &&
  [ -z "$(row_of controlplane.chiefd.rollback)" ] &&
  ! cmp -s "$BC" "$SCRATCH/chiefd-before-upgrade"; then
  ok "CDT-957 AC6: a sessionless ride-window handshake halt is a named WARN, the new chiefd stands, and verify exits 0"
else
  bad "CDT-957 AC6 sessionless ride: rc=$RC ride=$(status_of controlplane.chiefd.ride) currency=$(status_of controlplane.chiefd.currency) rollback=$(status_of controlplane.chiefd.rollback) row=$(row_with_fixit controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-before-upgrade"
reset_state

# AC3: a rider whose own state read fails is an `unreadable` verdict — a FAIL
# that names the unreadable read, never a PASS and never "not riding".
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_JOURNAL_BREAK_ON_RESTART=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: state unreadable" &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'no run was riding'; then
  ok "CDT-889 AC3: a rider whose journal cannot be read is an unreadable FAIL (exit 2)"
else
  bad "CDT-889 AC3 unreadable verdict: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC4: the upgrade verify FAILs, so the install rolls the saved binary back,
# restarts chiefd again, and the riding run survives BOTH restarts.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
cp -- "$BC" "$SCRATCH/chiefd-before-upgrade"
ride_run
ride_events
ride_road adopted
ride_socket
# A replaced binary is what makes cp_install restart chiefd (CDT-670 AC1); the
# stale start timestamp is the FAIL row that triggers the rollback.
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400
: >"$SYSTEMCTL_LOG"
run_setup
rides=$(grep -c -e 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG" 2>/dev/null || true)
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  cmp -s "$BC" "$SCRATCH/chiefd-before-upgrade" && [ "$rides" = '2' ]; then
  ok "CDT-829 AC4: a FAIL row restores the saved chiefd binary and restarts the unit twice (upgrade + rollback)"
else
  bad "CDT-829 AC4 rollback: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) rides=$rides restored=$(cmp -s "$BC" "$SCRATCH/chiefd-before-upgrade" && echo yes || echo no) row=$(row_of controlplane.chiefd.rollback)"
fi
if [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e "$RIDE_ID adopted"; then
  ok "CDT-829 AC4: the rollback row names the run riding the rollback restart too"
else
  bad "CDT-829 AC4 riding the rollback: $(row_of controlplane.chiefd.rollback)"
fi
if journal_intact; then
  ok "CDT-829 AC4: the two restarts wrote nothing to the run journal"
else
  bad "CDT-829 AC4: the journal changed across the restarts"
fi
if [ -z "$(ls -1 "${TMPDIR:-/tmp}"/dev-team-chiefd-previous.* 2>/dev/null)" ]; then
  ok "CDT-829 AC4: the saved binary is removed when the run ends"
else
  bad "CDT-829 AC4: a saved chiefd binary was left behind in \$TMPDIR"
fi
rm -f -- "$SCRATCH/chiefd-before-upgrade"
reset_state

# AC4 + SPEC-044 ### CDT-889 AC3: a rider the rollback's own ride window halts is
# a FAIL the rollback row names with its halt reason — the row never PASSes
# "the runs rode through the rollback too" over a halted verdict. The state
# fixture is the real `journalctl read --state` shape (status `halted`, the
# reason in the nested `halt` object).
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
cp -- "$BC" "$SCRATCH/chiefd-before-upgrade"
ride_run
ride_events
ride_road adopted
ride_session_row
ride_socket
printf '{"run_id":"%s","status":"halted","terminal":false,"owner":"host:1","token":1,"stall_limit_s":108,"last_heartbeat_ts":"%s","halt":{"reason":"handshake_failed","detail":"the session/load reload expired its bound","retry_budget":2,"retry_remaining":2,"ts":"%s","seq":4}}\n' \
  "$RIDE_ID" "$(fmt_ts -5)" "$(fmt_ts -1)" >"$JOURNAL_STATE.$RIDE_ID.after"
export CP_FAKE_EXECUTABLE=1
: >"$SYSTEMCTL_LOG"
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
  [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  cmp -s "$BC" "$SCRATCH/chiefd-before-upgrade"; then
  ok "CDT-889 AC3: a rider halted on the rollback restart rolls the binary back and FAILs both rows (exit 2)"
else
  bad "CDT-889 AC3 rollback halt: rc=$RC rollback=$(status_of controlplane.chiefd.rollback) ride=$(status_of controlplane.chiefd.ride) restored=$(cmp -s "$BC" "$SCRATCH/chiefd-before-upgrade" && echo yes || echo no) row=$(row_of controlplane.chiefd.rollback)"
fi
if row_of controlplane.chiefd.rollback | grep -qF -e "$RIDE_ID halted:handshake_failed" &&
  ! row_of controlplane.chiefd.rollback | grep -qF -e 'rode through the rollback too'; then
  ok "CDT-889 AC3: the rollback row names the halted rider and never claims the runs rode through"
else
  bad "CDT-889 AC3 rollback halt row: $(row_of controlplane.chiefd.rollback)"
fi
if row_with_fixit controlplane.chiefd.rollback | grep -qF -e 'handshake_failed'; then
  ok "CDT-889 AC3: the rollback fix-it names the halt reason the CDT-860 ladder reads"
else
  bad "CDT-889 AC3 rollback halt fix-it: $(row_with_fixit controlplane.chiefd.rollback)"
fi
rm -f -- "$SCRATCH/chiefd-before-upgrade"
reset_state

# ---- 11f. the CDT-831 upgrade incident (SPEC-044 CDT-831 AC1-AC6) -------------
#
# The 2026-12-14 16:27Z incident, reproduced end to end on a test unit and
# fixtures: an old-schema journal under a chiefd upgrade that moves the schema, a
# forced verify FAIL, a rollback that restores BOTH the binary and the journal
# copy, and a chiefd that serves GET /v1/version after the rollback. Nothing here
# is live: every binary is the fake build's, every unit path is the scratch $HOME,
# every journal is $SCRATCH/…/checkout/.claude/runs/run.db (CDT-831 AC6).

# AC1: the stale dist journal CLI is rebuilt before anything reads with it.
reset_state
mkdir -p "$CHECKOUT/control-plane/dist"
cat >"$CHECKOUT/control-plane/dist/journalctl" <<'STALE'
#!/usr/bin/env bash
# A journal CLI from an older install (journal schema 1). Against the schema-2
# journal the new chiefd wrote it refuses every read — the 16:27Z false FAIL.
printf 'journalctl read: journal is 2, this build writes 1\n' >&2
exit 1
STALE
chmod 755 "$CHECKOUT/control-plane/dist/journalctl"
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.probe)" = 'PASS' ] &&
  grep -qF -e 'CP_FAKE_JOURNAL_LOG' "$CHECKOUT/control-plane/dist/journalctl"; then
  ok "CDT-831 AC1: the install rebuilt the stale dist journal CLI before any verify read (rc 0, no false FAIL)"
else
  bad "CDT-831 AC1 stale reader: rc=$RC probe=$(status_of controlplane.probe) dist=$(head -n 4 "$CHECKOUT/control-plane/dist/journalctl" | tr '\n' '|')"
fi
if grep -qF -e "$CHECKOUT/control-plane/dist/journalctl read --run-id $PROBE_ID --state" "$JOURNAL_LOG"; then
  ok "CDT-831 AC1: the probe's journal reads ran through the freshly built CLI (dist path, AC11)"
else
  bad "CDT-831 AC1 verify reads: $(tr '\n' '|' <"$JOURNAL_LOG")"
fi
reset_state

# AC4: a terminal run the board also lists is never in the ride set — the
# completed probe run sits on the board beside the riding run.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1
run_setup
if [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: adopted" &&
  ! row_of controlplane.chiefd.ride | grep -qF -e "$PROBE_ID"; then
  ok "CDT-831 AC4: the ride row counts only the run that was active before the restart (the completed probe run is out)"
else
  bad "CDT-831 AC4 ride scope: ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# AC4: an unreadable verdict is never a PASS — a rider whose journal stops
# answering after the restart FAILs the ride row.
export CP_RIDE_WAIT=4 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
export CP_FAKE_EXECUTABLE=1 CP_FAKE_JOURNAL_BREAK_ON_RESTART=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: state unreadable" &&
  row_of controlplane.chiefd.ride | grep -qF -e 'an unreadable verdict is never a PASS'; then
  ok "CDT-831 AC4: a rider whose journal cannot be read FAILs the ride row (exit 2)"
else
  bad "CDT-831 AC4 unreadable rider: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
reset_state

# The incident: an upgrade whose chiefd moves the journal schema, a FAIL row that
# forces the rollback, and the restore of the binary AND the pre-migration journal.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
cp -- "$BC" "$SCRATCH/chiefd-previous"
ride_run
# The journal as the snapshot copies it: ride_run rewrote it (the riding run's
# run_started row), so this is the schema-1 journal the restore must return.
cp -- "$JOURNAL" "$SCRATCH/journal-schema1"
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_DB_SCHEMA_MIGRATE=1
: >"$SYSTEMCTL_LOG"
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  cmp -s "$BC" "$SCRATCH/chiefd-previous"; then
  ok "CDT-831 AC2: the forced verify FAIL rolled the previous chiefd binary back (exit 2)"
else
  bad "CDT-831 AC2 binary rollback: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) restored=$(cmp -s "$BC" "$SCRATCH/chiefd-previous" && echo yes || echo no) row=$(row_of controlplane.chiefd.rollback)"
fi
if [ -s "$MIGRATE_LOG" ] && [ "$(count_lines 'schema 2' "$JOURNAL")" = '0' ] &&
  cmp -s "$JOURNAL" "$SCRATCH/journal-schema1"; then
  ok "CDT-831 AC2: the new chiefd migrated the journal schema and the rollback restored the pre-migration copy with the binary"
else
  bad "CDT-831 AC2 journal restore: migrated=$(count_lines 'migrated' "$MIGRATE_LOG") markers=$(count_lines 'schema 2' "$JOURNAL") equal=$(cmp -s "$JOURNAL" "$SCRATCH/journal-schema1" && echo yes || echo no)"
fi
if row_of controlplane.chiefd.rollback | grep -qF -e 'the run journal copy' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'SPEC-044 CDT-831 AC2'; then
  ok "CDT-832 AC3: a journal whose schema this driver cannot read keeps the CDT-831 AC2 copy restore and names it"
else
  bad "CDT-832 AC3 unreadable-schema row detail: $(row_of controlplane.chiefd.rollback)"
fi
if [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'it serves version 0.4.0 commit abc1234' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'is-active: active'; then
  ok "CDT-831 AC3: the rollback PASS names its proof — the unit is active and GET /v1/version answers a version"
else
  bad "CDT-831 AC3 rollback proof: $(row_of controlplane.chiefd.rollback)"
fi
if [ "$(count_lines '/v1/version' "$CURL_LOG")" -ge '2' ] &&
  tail -n 6 "$CURL_LOG" | grep -qF -e '/v1/version'; then
  ok "CDT-831 AC3: the served-version read ran after the rollback restart (chiefd serves GET /v1/version)"
else
  bad "CDT-831 AC3 read order: $(tr '\n' '|' <"$CURL_LOG")"
fi
if [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e "$RIDE_ID adopted"; then
  ok "CDT-831 AC4: the rollback rode the active run through the second restart and named it"
else
  bad "CDT-831 AC4 rollback ride: $(row_of controlplane.chiefd.rollback)"
fi
if [ -z "$(ls -1 "${TMPDIR:-/tmp}"/dev-team-run-db-previous.* 2>/dev/null)" ]; then
  ok "CDT-831 AC2: the journal copy is removed when the run ends"
else
  bad "CDT-831 AC2: a saved run.db copy was left behind in \$TMPDIR"
fi
rm -f -- "$SCRATCH/chiefd-previous" "$SCRATCH/journal-schema1"
reset_state

# AC3: a rollback whose unit comes back NOT active — the crash-loop /
# start-limit-hit shape of the incident — is a FAIL that names both facts.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_UNIT_ACTIVE=failed
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'is-active: failed' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'it serves version 0.4.0'; then
  ok "CDT-831 AC3: a unit that is not active after the rollback is a FAIL that names both readings (exit 2)"
else
  bad "CDT-831 AC3 not-active: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) row=$(row_of controlplane.chiefd.rollback)"
fi
reset_state
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_VERSION_FAIL=1
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.currency)" = 'FAIL' ] &&
  [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'the served version is unreadable' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'is-active: active'; then
  ok "CDT-831 AC3/AC5: an unreadable served version FAILs the currency row and refuses the rollback PASS (exit 2)"
else
  bad "CDT-831 AC3 unreadable served version: rc=$RC currency=$(status_of controlplane.chiefd.currency) rolled=$(status_of controlplane.chiefd.rollback) row=$(row_of controlplane.chiefd.rollback)"
fi
reset_state

# AC2, the refusal arm: a snapshot that cannot copy the journal refuses the
# rollback and leaves the new binary in place. chmod 000 blocks the copy only for
# a non-root user, so the case says so on a root run.
if [ "$(id -u)" -ne 0 ]; then
  export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
  run_setup
  cp -- "$BC" "$SCRATCH/chiefd-previous"
  cp -- "$JOURNAL" "$SCRATCH/journal.copy"
  chmod 000 "$JOURNAL"
  export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400
  run_setup
  chmod 644 "$JOURNAL"
  if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
    row_of controlplane.chiefd.rollback | grep -qF -e 'REFUSED' &&
    row_of controlplane.chiefd.rollback | grep -qF -e 'the new chiefd binary stays' &&
    ! cmp -s "$BC" "$SCRATCH/chiefd-previous" && journal_intact; then
    ok "CDT-831 AC2: a journal the snapshot cannot copy refuses the rollback (the new binary stays, the journal is untouched)"
  else
    bad "CDT-831 AC2 refusal: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) restored=$(cmp -s "$BC" "$SCRATCH/chiefd-previous" && echo yes || echo no) row=$(row_of controlplane.chiefd.rollback)"
  fi
  rm -f -- "$SCRATCH/chiefd-previous"
else
  ok "CDT-831 AC2 refusal: SKIP (root ignores chmod 000, so the copy cannot be forced to fail)"
fi
reset_state

# ---- 11f. SPEC-044 CDT-832: the row-safe rollback, bounded version reads -----
#
# The 2026-12-14 21:26Z live upgrade rolled back a ride it had already earned and
# then dropped 39 journal rows on the way out. These cases cover the driver's
# half: the rollback restore carries every row through the moment the new chiefd
# stopped (AC3), the discarded chiefd's takeover rows stay auditable (AC4), and
# the served-version read waits the post-restart window before it FAILs (AC5).
# The journal here is a real sqlite database, because a restore of a row set is
# only provable against a journal that has rows.

SJOURNAL="$SCRATCH/sqlite-run.db"

seed_journal() { # seed_journal <schema-version> [no-events] [keyed] [release] —
  # the journal shape journal.Open writes: journal_meta with schema_version, and
  # the events table with the shipped column set (two rows) plus the shipped
  # unique index idx_events_idem and the shipped append-only triggers
  # (journal/schema.sql). `no-events` seeds a journal with no events table, the
  # shape no row move can read. `keyed` gives the second row an idempotency_key,
  # the key a discarded chiefd can collide with when its row moves. `release`
  # adds the CDT-838 slot.release row a halted run leaves — the row a restored
  # build predates (SPEC-044 CDT-840 AC2).
  local key='null' release=0 _a
  for _a in "$@"; do
    case "$_a" in
      keyed) key="'agent:start:CDT-832#1'" ;;
      release) release=1 ;;
    esac
  done
  rm -f -- "$SJOURNAL" "$SJOURNAL-wal" "$SJOURNAL-shm"
  sqlite3 "$SJOURNAL" \
    "create table journal_meta (key text primary key, value text not null);
     insert into journal_meta (key, value) values ('schema_version', '$1');" || return 1
  if [ "${2:-}" = 'no-events' ]; then
    return 0
  fi
  sqlite3 "$SJOURNAL" \
    "create table events (seq integer primary key autoincrement, ts text not null,
       run_id text not null, kind text not null, payload_json text not null default '{}',
       idempotency_key text, card_path text, card_ts text, card_run_id text);
     create unique index idx_events_idem on events (idempotency_key)
       where idempotency_key is not null;
     create trigger events_no_update before update on events
       begin select raise(abort, 'events is append-only: UPDATE is not a legal write'); end;
     create trigger events_no_delete before delete on events
       begin select raise(abort, 'events is append-only: DELETE is not a legal write'); end;
     insert into events (ts, run_id, kind, idempotency_key) values
       ('2026-12-14T09:00:00Z', 'CDT-832-run', 'run_claimed', null),
       ('2026-12-14T09:00:01Z', 'CDT-832-run', 'run_started', $key);" || return 1
  if [ "$release" = 1 ]; then
    sqlite3 "$SJOURNAL" \
      "insert into events (ts, run_id, kind, payload_json) values
        ('2026-12-15T14:16:04Z', 'CDT-832-run', 'side_effect',
         '{\"effect\":\"slot.release\",\"intent\":{\"reason\":\"halted:operator_halt\"}}');" ||
      return 1
  fi
}

journal_count() { # journal_count <db> [<kind>] — the events row count
  if [ -n "${2:-}" ]; then
    sqlite3 "$1" "select count(*) from events where kind = '$2'" 2>/dev/null || printf 'unreadable'
    return 0
  fi
  sqlite3 "$1" 'select count(*) from events' 2>/dev/null || printf 'unreadable'
}

journal_version() { # journal_version <db> — the stored schema_version
  sqlite3 "$1" "select value from journal_meta where key = 'schema_version'" 2>/dev/null ||
    printf 'unreadable'
}

if ! command -v sqlite3 >/dev/null 2>&1; then
  ok "CDT-832 AC3/AC4: SKIP (no sqlite3 — the journal-row arms need a real journal)"
  ok "CDT-832 AC4: SKIP (no sqlite3)"
  ok "CDT-832 AC3 refusal: SKIP (no sqlite3)"
else

# AC3 + AC4, the stop-copy arm: the discarded chiefd wrote rows and kept the
# schema, so the journal at the stop moment is the shape the saved binary opens
# and carries every row.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
seed_journal 2
cp -- "$BC" "$SCRATCH/chiefd-previous"
export DEVTEAM_RUN_DB="$SJOURNAL"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_DB_ROWS_ON_RESTART=2
run_setup
if [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'the copy taken the moment the new chiefd stopped' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'the bound is zero (SPEC-044 CDT-832 AC3/AC4)'; then
  ok "CDT-832 AC3: the rollback restores the stop-moment copy and states the bound as zero"
else
  bad "CDT-832 AC3 stop arm: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) row=$(row_of controlplane.chiefd.rollback)"
fi
if [ "$(journal_count "$SJOURNAL")" = '4' ] && [ "$(journal_version "$SJOURNAL")" = '2' ]; then
  ok "CDT-832 AC3: the restored journal carries all 4 rows (2 before, 2 written by the discarded chiefd) at the schema the saved binary opens"
else
  bad "CDT-832 AC3 row count: rows=$(journal_count "$SJOURNAL") schema=$(journal_version "$SJOURNAL")"
fi
if [ "$(journal_count "$SJOURNAL" 'run_progress')" = '2' ]; then
  ok "CDT-832 AC4: the discarded chiefd's 2 takeover rows are in the restored journal (auditable)"
else
  bad "CDT-832 AC4 takeover rows: new_rows=$(journal_count "$SJOURNAL" 'run_progress')"
fi
if [ -z "$(ls -1 "${TMPDIR:-/tmp}"/dev-team-run-db-stopped.* 2>/dev/null)" ]; then
  ok "CDT-832 AC3: the stop-moment copy is removed when the run ends"
else
  bad "CDT-832 AC3: a stop-moment copy was left behind in \$TMPDIR"
fi
unset DEVTEAM_RUN_DB
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC3, the row-move arm: the discarded chiefd raised the schema, so the stop copy
# is a journal the saved binary cannot open. The restore keeps the pre-open copy
# and moves the newer rows into it — no row lost, and the old binary still opens.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
seed_journal 1
cp -- "$BC" "$SCRATCH/chiefd-previous"
export DEVTEAM_RUN_DB="$SJOURNAL"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_DB_ROWS_ON_RESTART=2 CP_FAKE_DB_SCHEMA_BUMP=2
run_setup
if [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'were moved into it' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'the bound is zero (SPEC-044 CDT-832 AC3/AC4)'; then
  ok "CDT-832 AC3: across a schema bump the rollback moves the discarded chiefd's rows into the pre-open copy"
else
  bad "CDT-832 AC3 move arm: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) row=$(row_of controlplane.chiefd.rollback)"
fi
if [ "$(journal_count "$SJOURNAL")" = '4' ] && [ "$(journal_version "$SJOURNAL")" = '1' ]; then
  ok "CDT-832 AC3: the restored journal opens on the saved binary's schema 1 and carries all 4 rows"
else
  bad "CDT-832 AC3 move-arm rows: rows=$(journal_count "$SJOURNAL") schema=$(journal_version "$SJOURNAL")"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC3, the collision arm: the discarded chiefd wrote a row whose idempotency_key
# the pre-open copy already carries, so the unique index idx_events_idem refuses
# it and the move cannot land every row. The rollback must refuse: a silent skip
# lets the restore row claim a zero bound over a row that is absent (the CDT-742
# shape — an adoption claimed for a runner the discarded chiefd spawned).
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
seed_journal 1 keyed
cp -- "$BC" "$SCRATCH/chiefd-previous"
export DEVTEAM_RUN_DB="$SJOURNAL"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_DB_SCHEMA_BUMP=2
export CP_FAKE_DB_DUP_KEY_ON_RESTART='agent:start:CDT-832#1'
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'the rollback is REFUSED and the new chiefd binary stays' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'idempotency_key' &&
  ! cmp -s "$BC" "$SCRATCH/chiefd-previous"; then
  ok "CDT-832 AC3: a row the destination refuses on its unique idempotency_key refuses the rollback and names it (exit 2)"
else
  bad "CDT-832 AC3 collision: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) restored=$(cmp -s "$BC" "$SCRATCH/chiefd-previous" && echo yes || echo no) row=$(row_of controlplane.chiefd.rollback)"
fi
if ! row_of controlplane.chiefd.rollback | grep -qF -e 'the bound is zero'; then
  ok "CDT-832 AC3: the refused restore never claims that no row is absent"
else
  bad "CDT-832 AC3 collision claim: row=$(row_of controlplane.chiefd.rollback)"
fi
if [ -z "$(ls -1 "${TMPDIR:-/tmp}"/dev-team-run-db-stopped.* 2>/dev/null)" ]; then
  ok "CDT-832 AC3: a refused move leaves no stop-moment copy behind"
else
  bad "CDT-832 AC3 collision: a stop-moment copy was left behind in \$TMPDIR"
fi
unset DEVTEAM_RUN_DB
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC3, the refusal arm: the rows cannot be read, so the rollback refuses and the
# new binary stays — a rollback never trades rows for a binary.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
seed_journal 1 no-events
cp -- "$BC" "$SCRATCH/chiefd-previous"
export DEVTEAM_RUN_DB="$SJOURNAL"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_DB_SCHEMA_ONLY=2
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'the rollback is REFUSED and the new chiefd binary stays' &&
  ! cmp -s "$BC" "$SCRATCH/chiefd-previous"; then
  ok "CDT-832 AC3: rows that cannot be moved refuse the rollback and leave the new binary in place (exit 2)"
else
  bad "CDT-832 AC3 refusal: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) restored=$(cmp -s "$BC" "$SCRATCH/chiefd-previous" && echo yes || echo no) row=$(row_of controlplane.chiefd.rollback)"
fi
unset DEVTEAM_RUN_DB
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# ---- 11g. SPEC-044 CDT-840: the restore at replay strength, the scope evidence --
#
# AC2 is the 2026-12-15 rollback's second defect. The restored 0.9.32 binary
# OPENED the journal the 0.9.33 chiefd wrote — schema strength, which is what
# CDT-832 AC3 proves — and refused to REPLAY the slot.release row CDT-838's sweep
# wrote for a halted run: every run read answered `journal: replay seq N
# (side_effect)` and the UI lost its run list while the unit sat active. The
# restore now relocates a refused row into a named file beside the journal,
# verbatim: out of the journal, so the restored binary replays clean, and into
# the sidecar, so the record keeps it. The fixture journal is the shipped shape —
# the append-only triggers and the slot.release row included.
SIDECAR="$SJOURNAL.replay-refused.ndjson"
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1 CP_REPLAY_MAX=4 CP_REPLAY_WAIT=20
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
seed_journal 2 keyed release
cp -- "$BC" "$SCRATCH/chiefd-previous"
export DEVTEAM_RUN_DB="$SJOURNAL"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_REPLAY_REFUSES='slot.release'
export CP_FAKE_REPLAY_AFTER_RESTARTS=2
run_setup
if [ "$(status_of controlplane.chiefd.api)" = 'FAIL' ] &&
  [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ]; then
  ok "CDT-840 AC2: the incident, reproduced — the rider rode before the restore and the restored build refuses to replay the row the newer build wrote"
else
  bad "CDT-840 AC2 pre-restore reads: api=$(status_of controlplane.chiefd.api) ride=$(status_of controlplane.chiefd.ride)"
fi
if [ "$(status_of controlplane.chiefd.rollback)" = 'PASS' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'refuses to replay' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'replay-refused.ndjson' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'no row is dropped'; then
  ok "CDT-840 AC2: the rollback relocated the refused row and names the sidecar in its PASS"
else
  bad "CDT-840 AC2 rollback row: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) row=$(row_of controlplane.chiefd.rollback)"
fi
if [ -f "$SIDECAR" ] && grep -qF -e '"seq":3' "$SIDECAR" &&
  grep -qF -e '"kind":"side_effect"' "$SIDECAR" &&
  grep -qF -e 'slot.release' "$SIDECAR" && grep -qF -e 'halted:operator_halt' "$SIDECAR"; then
  ok "CDT-840 AC2: the sidecar beside the restored journal carries the row — seq, kind, and payload intact"
else
  bad "CDT-840 AC2 sidecar: $(cat "$SIDECAR" 2>/dev/null || echo '(no sidecar file)')"
fi
# `tr -d ' '` is the BSD wc shim: macOS pads the count with leading spaces.
if [ "$(wc -l <"$SIDECAR" 2>/dev/null | tr -d ' ')" = '1' ]; then
  ok "CDT-840 AC2: the sidecar carries the one relocated row, no more"
else
  bad "CDT-840 AC2 sidecar lines: $(tr '\n' '|' <"$SIDECAR" 2>/dev/null)"
fi
if [ "$(journal_count "$SJOURNAL")" = '2' ] &&
  [ "$(journal_count "$SJOURNAL" 'side_effect')" = '0' ]; then
  ok "CDT-840 AC2: the refused row is out of the restored journal, so the restored binary replays it clean"
else
  bad "CDT-840 AC2 journal rows: rows=$(journal_count "$SJOURNAL") side_effects=$(journal_count "$SJOURNAL" 'side_effect')"
fi
if [ "$(sqlite3 "$SJOURNAL" "select count(*) from sqlite_master
      where type = 'trigger' and name = 'events_no_delete'" 2>/dev/null)" = '1' ] &&
  ! sqlite3 "$SJOURNAL" 'delete from events where seq = 1' >/dev/null 2>&1; then
  ok "CDT-840 AC2: the move hands the journal back its append-only trigger (a DELETE is refused again)"
else
  bad "CDT-840 AC2 append-only guard: triggers=$(sqlite3 "$SJOURNAL" "select count(*) from sqlite_master where type = 'trigger'" 2>/dev/null)"
fi
run_setup --status
if [ "$(status_of controlplane.chiefd.api)" = 'PASS' ]; then
  ok "CDT-840 AC2: read again after the restore, the run read answers HTTP 200 — the run list is back"
else
  bad "CDT-840 AC2 api after the restore: api=$(status_of controlplane.chiefd.api) row=$(row_of controlplane.chiefd.api)"
fi
unset DEVTEAM_RUN_DB
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC2, the bound: a replay pass that spends its move bound FAILs, names the seq
# and the file it is relocating into, and leaves the row IN the journal. A row is
# never dropped to make a row pass.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1 CP_REPLAY_MAX=0 CP_REPLAY_WAIT=20
run_setup
seed_journal 2 keyed release
cp -- "$BC" "$SCRATCH/chiefd-previous"
export DEVTEAM_RUN_DB="$SJOURNAL"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 CP_FAKE_REPLAY_REFUSES='slot.release'
export CP_FAKE_REPLAY_AFTER_RESTARTS=2
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.rollback)" = 'FAIL' ] &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'still refuses to replay seq 3' &&
  row_of controlplane.chiefd.rollback | grep -qF -e 'replay-refused.ndjson' &&
  [ "$(journal_count "$SJOURNAL")" = '3' ] && [ ! -f "$SIDECAR" ]; then
  ok "CDT-840 AC2: a replay pass that spends its bound FAILs, names seq and file, and drops no row (exit 2)"
else
  bad "CDT-840 AC2 bound: rc=$RC rolled=$(status_of controlplane.chiefd.rollback) rows=$(journal_count "$SJOURNAL") row=$(row_of controlplane.chiefd.rollback)"
fi
unset DEVTEAM_RUN_DB
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC4: the ride row names the damage. A rider that names no road inside the ride
# window whose shim scope systemd reports as inactive is a run the takeover ended
# with its scope — the detail carries the scope unit name beside the run id
# (`CDT-829-ride: not riding` alone is not the detail SPEC-044 AC4 accepts). The
# name is the UNIT alone: systemd 262 answers `list-units -p UNIT --value` with
# the whole row, so a state or description token of that row in the detail is the
# row read by words (SPEC-044 CDT-880 AC1).
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 \
  CP_FAKE_SHIM_SCOPES="dev-team-shim-$RIDE_ID-4242.scope=inactive dev-team-shim-other-9.scope=active"
run_setup
if [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e \
    "$RIDE_ID: not riding — its shim scope ended (dev-team-shim-$RIDE_ID-4242.scope)" &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'dev-team-shim-other-9.scope' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e '[systemd-run]' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'chief-shim serve' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'loaded inactive'; then
  ok "CDT-840 AC4 + CDT-880 AC1: the ride FAIL names the ended scope unit alone beside the run id — only the ended one, and no fragment of the listing row"
else
  bad "CDT-840 AC4 ride detail: ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC4's other side: a rider whose shim scope stands is the plain not-riding FAIL.
# The scope note is evidence systemd gave, never a formula the row appends.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 \
  CP_FAKE_SHIM_SCOPES="dev-team-shim-$RIDE_ID-4242.scope=active"
run_setup
if [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: not riding;" &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'shim scope ended'; then
  ok "CDT-840 AC4: a standing shim scope adds no scope note — the detail names only what systemd reported"
else
  bad "CDT-840 AC4 standing scope: ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# SPEC-044 CDT-880 AC1, the 2026-12-18 incident (`setup-210.log` row 72): systemd
# 262 answers `list-units -p UNIT --value` with the FULL row, and the ride check
# read that row by words — the unit answered `active`, the state and description
# tokens answered non-active, and an ACTIVE rider's row was reported as ended
# scopes: the ride row FAILed, the upgrade rolled back, and the run kept running
# the whole time. An active full-row scope is a standing scope: the ride row
# PASSes and carries no ended-scope note.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road adopted
ride_socket
export CP_FAKE_EXECUTABLE=1 \
  CP_FAKE_SHIM_SCOPES="dev-team-shim-$RIDE_ID-4242.scope=active"
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.ride)" = 'PASS' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e \
    "$RIDE_ID: adopted through its shim, no new attempt" &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'shim scope ended' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e '[systemd-run]' &&
  ! row_of controlplane.chiefd.ride | grep -qF -e 'chief-shim serve'; then
  ok "CDT-880 AC1: an active full-row list-units scope stands — the ride row PASSes with no ended-scope note and no row token (rc 0, no rollback)"
else
  bad "CDT-880 AC1 active full row: rc=$RC ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC4, the live incident's shape: systemd FREES a stopped transient scope, so
# `list-units` answers nothing for the ended unit after the restart. The ride row
# still FAILs and still names the unit, read from the pre-restart snapshot —
# `CDT-742-r3: not riding` with no unit named is the detail AC4 refuses.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 \
  CP_FAKE_SHIM_SCOPES="dev-team-shim-$RIDE_ID-4242.scope=active" \
  CP_FAKE_SHIM_SCOPES_GONE="dev-team-shim-$RIDE_ID-4242.scope" \
  CP_FAKE_SHIM_SCOPES_GONE_AFTER=2
run_setup
if [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e \
    "$RIDE_ID: not riding — its shim scope ended (dev-team-shim-$RIDE_ID-4242.scope)" &&
  row_of controlplane.chiefd.ride | grep -qF -e 'the ride window spent its 6 s bound' &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e \
    "$CHECKOUT/control-plane/dist/journalctl read --run-id" &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e \
    'the road is the `adopted attempt N` stint label' &&
  row_with_fixit controlplane.chiefd.ride | grep -qF -e \
    'systemctl --user restart $(cp_unit_name chiefd)'; then
  ok "CDT-840 AC4: a freed transient scope is named from the pre-restart snapshot, names the spent bound, and the fix-it names this build's CLI, the road, and the restart"
else
  bad "CDT-840 AC4 freed scope: ride=$(status_of controlplane.chiefd.ride) row=$(row_with_fixit controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC4, the CDT-836 shape: the takeover re-spawned the run, so its journal road
# reads `fallback`, and its shim scope is gone. A road row does not excuse the
# ended scope — the FAIL rides off the scope end, not off the not-riding verdict.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_road fallback
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 \
  CP_FAKE_SHIM_SCOPES="dev-team-shim-$RIDE_ID-4242.scope=active" \
  CP_FAKE_SHIM_SCOPES_GONE="dev-team-shim-$RIDE_ID-4242.scope" \
  CP_FAKE_SHIM_SCOPES_GONE_AFTER=2
run_setup
if [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: fallback: re-spawn (no shim)" &&
  row_of controlplane.chiefd.ride | grep -qF -e \
    "its shim scope ended (dev-team-shim-$RIDE_ID-4242.scope)"; then
  ok "CDT-840 AC4: a fallback rider whose scope was freed FAILs the row and names the unit (no rollback)"
else
  bad "CDT-840 AC4 fallback scope: ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC4, the unreadable rider with freed evidence: the journal cannot be read at
# all, so the unreadable verdict still wins the row, and the scope reading —
# taken from systemd, not the journal — names the unit the takeover freed
# (SPEC-044 CDT-840 AC4).
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
ride_run
ride_events
ride_socket
export CP_FAKE_EXECUTABLE=1 CP_FAKE_START_TS=-86400 \
  CP_FAKE_JOURNAL_BREAK_ON_RESTART=1 \
  CP_FAKE_SHIM_SCOPES="dev-team-shim-$RIDE_ID-4242.scope=active" \
  CP_FAKE_SHIM_SCOPES_GONE="dev-team-shim-$RIDE_ID-4242.scope" \
  CP_FAKE_SHIM_SCOPES_GONE_AFTER=2
run_setup
if [ "$(status_of controlplane.chiefd.ride)" = 'FAIL' ] &&
  row_of controlplane.chiefd.ride | grep -qF -e 'an unreadable verdict is never a PASS' &&
  row_of controlplane.chiefd.ride | grep -qF -e "$RIDE_ID: state unreadable" &&
  row_of controlplane.chiefd.ride | grep -qF -e \
    "its shim scope ended (dev-team-shim-$RIDE_ID-4242.scope)"; then
  ok "CDT-840 AC4: an unreadable rider whose scope was freed keeps the unreadable verdict and names the unit in its detail"
else
  bad "CDT-840 AC4 unreadable scope: ride=$(status_of controlplane.chiefd.ride) row=$(row_of controlplane.chiefd.ride)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

fi

# AC5: after the upgrade restart the served-version read is retried to the bound,
# so a chiefd that serves a moment later is a PASS, not a false FAIL.
export CP_RIDE_WAIT=6 CP_RIDE_POLL=1
run_setup
cp -- "$BC" "$SCRATCH/chiefd-previous"
export CP_FAKE_EXECUTABLE=1 CP_FAKE_VERSION_REFUSE=2
: >"$CURL_LOG"
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.currency)" = 'PASS' ] &&
  row_of controlplane.chiefd.currency | grep -qF -e 'it serves version 0.4.0 commit abc1234' &&
  [ "$(count_lines '/v1/version' "$CURL_LOG")" -ge '3' ]; then
  ok "CDT-832 AC5: two refused reads after the restart are retried — the currency row PASSes inside the window"
else
  bad "CDT-832 AC5 retry: rc=$RC currency=$(status_of controlplane.chiefd.currency) reads=$(count_lines '/v1/version' "$CURL_LOG") row=$(row_of controlplane.chiefd.currency)"
fi
rm -f -- "$SCRATCH/chiefd-previous"
reset_state

# AC5, the bound: a read that never answers FAILs only after the window, and the
# detail names the failed read and the elapsed wait. The bound stays the ride
# bound (the CDT-808 rule: a restructured wait, never a widened one).
export CP_RIDE_WAIT=2 CP_RIDE_POLL=1
run_setup
export CP_FAKE_EXECUTABLE=1 CP_FAKE_VERSION_REFUSE=99
: >"$CURL_LOG"
run_setup
if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.currency)" = 'FAIL' ] &&
  row_of controlplane.chiefd.currency | grep -qF -e 'GET http://127.0.0.1:8090/v1/version exit 7' &&
  row_of controlplane.chiefd.currency | grep -qF -e 'retried for ' &&
  row_of controlplane.chiefd.currency | grep -qF -e 'against the 2s post-restart bound' &&
  [ "$(count_lines '/v1/version' "$CURL_LOG")" -ge '2' ]; then
  ok "CDT-832 AC5: a served-version read that never answers FAILs at the bound and names the read and the elapsed wait"
else
  bad "CDT-832 AC5 bound: rc=$RC currency=$(status_of controlplane.chiefd.currency) reads=$(count_lines '/v1/version' "$CURL_LOG") row=$(row_of controlplane.chiefd.currency)"
fi
reset_state

# ---- 11h. the phone channel (SPEC-064 ### CDT-905) -------------------------
#
# The channel is the `phone_sid` string in $MROOT/.claude/dev-team/config.json:
# /setup control-plane is its writer, control-plane/chief its reader, and
# `controlplane.chiefd.phone` reports the state. These cases own the writer, the
# flags, the atomic key-preserving write, and the row's three states; the
# restart on a changed setting is skills/control-plane/test-units.sh (AC4), and
# the reader's calls are the Go lane (control-plane/test.sh).

phone_cfg() { # phone_cfg — the setting's value, '' when the key is not there
  [ -f "$PHONE_CFG" ] || return 0
  jq -r 'if type == "object" and has("phone_sid") then (.phone_sid | tostring) else "" end' \
    "$PHONE_CFG" 2>/dev/null || printf 'unreadable\n'
}

phone_seed() { # phone_seed <json> — plant the project config verbatim
  mkdir -p "$(dirname -- "$PHONE_CFG")"
  printf '%s\n' "$1" >"$PHONE_CFG"
}

# The off default: a node with no config file at all.
reset_state
run_setup
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.phone)" = 'WARN' ]; then
  ok "AC3: a node with no phone setting reports the row as off (WARN) and exits 0"
else
  bad "AC3 off: rc=$RC row=$(row_of controlplane.chiefd.phone)"
fi
if row_with_fixit controlplane.chiefd.phone | grep -qF -- '--phone-sid'; then
  ok "AC3: the off row's fix line names --phone-sid"
else
  bad "AC3 off fix: $(row_with_fixit controlplane.chiefd.phone)"
fi
if [ ! -e "$PHONE_CFG" ]; then
  ok "AC2: the off default is a real absence — a bare install writes no config file"
else
  bad "AC2: a bare install created $PHONE_CFG: $(cat "$PHONE_CFG")"
fi

# A bare install never reads ~/.claude/transcript/ for a sid (AC2).
reset_state
mkdir -p "$HOME/.claude/transcript/operator-transcript-session"
run_setup
if [ ! -e "$PHONE_CFG" ] || [ -z "$(phone_cfg)" ]; then
  ok "AC2: a bare install guesses nothing — a transcript dir under \$HOME names no setting"
else
  bad "AC2: the install resolved a sid from the transcript dir: $(phone_cfg)"
fi

# --phone-sid writes the key, keeps every other key, and reports configured.
reset_state
phone_seed '{"schema": 1, "linear_sync": true}'
run_setup --phone-sid ops-session-1
if [ "$RC" -eq 0 ] && [ "$(phone_cfg)" = 'ops-session-1' ]; then
  ok "AC2: --phone-sid writes phone_sid into .claude/dev-team/config.json"
else
  bad "AC2 --phone-sid: rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi
if [ "$(jq -r '.linear_sync' "$PHONE_CFG" 2>/dev/null)" = 'true' ] &&
  [ "$(jq -r '.schema' "$PHONE_CFG" 2>/dev/null)" = '1' ]; then
  ok "AC2: the write is key-preserving — linear_sync and schema survive phone_sid"
else
  bad "AC2 key preservation: $(cat "$PHONE_CFG")"
fi
if [ "$(status_of controlplane.chiefd.phone)" = 'PASS' ]; then
  ok "AC3: a configured channel reports the row as configured (PASS)"
else
  bad "AC3 configured: row=$(row_of controlplane.chiefd.phone)"
fi

# --status writes nothing: the setting's bytes and mtime are untouched (AC2).
CFG_M=$(mtime_of "$PHONE_CFG")
CFG_B=$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(mtime_of "$PHONE_CFG")" = "$CFG_M" ] &&
  [ "$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')" = "$CFG_B" ]; then
  ok "AC2: --status writes nothing — the setting keeps its bytes and its mtime"
else
  bad "AC2 --status wrote the setting: $(cat "$PHONE_CFG")"
fi

# A bare install keeps a configured value when no session env resolves (AC2).
reset_state
phone_seed '{"schema": 1, "linear_sync": false, "phone_sid": "kept-session"}'
run_setup
if [ "$(phone_cfg)" = 'kept-session' ]; then
  ok "AC2: a bare install keeps the configured phone_sid with no session env"
else
  bad "AC2 keep: cfg=$(cat "$PHONE_CFG")"
fi

# The env resolution order: INTERCOM_SID wins, then CLAUDE_SESSION_ID; a value
# that is not a usable sid resolves to nothing and keeps the setting (AC2).
reset_state
export INTERCOM_SID='env-intercom-session' CLAUDE_SESSION_ID='env-claude-session'
run_setup
if [ "$(phone_cfg)" = 'env-intercom-session' ]; then
  ok "AC2: a bare install resolves INTERCOM_SID first"
else
  bad "AC2 INTERCOM_SID: cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi
reset_state
unset INTERCOM_SID
export CLAUDE_SESSION_ID='env-claude-session'
run_setup
if [ "$(phone_cfg)" = 'env-claude-session' ]; then
  ok "AC2: with INTERCOM_SID absent a bare install resolves CLAUDE_SESSION_ID"
else
  bad "AC2 CLAUDE_SESSION_ID: cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi
reset_state
phone_seed '{"schema": 1, "linear_sync": true, "phone_sid": "kept-session"}'
export INTERCOM_SID='bad sid' CLAUDE_SESSION_ID='../../escape'
run_setup
if [ "$RC" -eq 0 ] && [ "$(phone_cfg)" = 'kept-session' ] &&
  [ "$(jq -r '.linear_sync' "$PHONE_CFG")" = 'true' ]; then
  ok "AC2: an unusable env sid resolves to nothing — the setting and every other key stand"
else
  bad "AC2 unusable env sid: rc=$RC cfg=$(cat "$PHONE_CFG")"
fi
unset INTERCOM_SID CLAUDE_SESSION_ID

# An invalid --phone-sid exits 64 and writes nothing (AC2).
reset_state
run_setup --phone-sid 'bad sid'
if [ "$RC" -eq 64 ] && [ ! -e "$PHONE_CFG" ]; then
  ok "AC2: --phone-sid with an unusable sid exits 64 and creates nothing"
else
  bad "AC2 invalid sid: rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi
phone_seed '{"schema": 1, "linear_sync": true, "phone_sid": "kept-session"}'
# 129 chars is one past the grammar's ceiling.
LONG_SID=$(awk 'BEGIN{s="";for(i=0;i<129;i++)s=s"x";printf "%s",s}')
for bad_sid in '.' '..' '.hidden' 'a..b' "$LONG_SID" 'has/slash'; do
  CFG_B=$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')
  run_setup --phone-sid "$bad_sid"
  if [ "$RC" -eq 64 ] && [ "$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')" = "$CFG_B" ]; then
    ok "AC2: --phone-sid '$bad_sid' exits 64 and writes nothing"
  else
    bad "AC2 --phone-sid '$bad_sid': rc=$RC cfg=$(cat "$PHONE_CFG")"
  fi
done
run_setup --phone-sid
if [ "$RC" -eq 64 ]; then
  ok "AC2: --phone-sid with no value exits 64"
else
  bad "AC2 --phone-sid no value: rc=$RC"
fi

# A grammar-legal sid of every shape the CLI accepts is written (AC2).
reset_state
run_setup --phone-sid 'A.b-c_9'
if [ "$RC" -eq 0 ] && [ "$(phone_cfg)" = 'A.b-c_9' ]; then
  ok "AC2: the intercom grammar (letters, digits, dot, dash, underscore) is accepted"
else
  bad "AC2 grammar sid: rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi

# --phone-off clears the key and keeps every other key (AC2).
reset_state
phone_seed '{"schema": 1, "linear_sync": true, "phone_sid": "to-clear"}'
run_setup --phone-off
if [ "$RC" -eq 0 ] && { [ ! -e "$PHONE_CFG" ] ||
  [ "$(jq -r 'has("phone_sid")' "$PHONE_CFG" 2>/dev/null)" = 'false' ]; }; then
  ok "AC2: --phone-off clears phone_sid"
else
  bad "AC2 --phone-off: rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi
if [ "$(jq -r '.linear_sync' "$PHONE_CFG" 2>/dev/null)" = 'true' ]; then
  ok "AC2: the clear keeps every other key — linear_sync survives --phone-off"
else
  bad "AC2 --phone-off key loss: $(cat "$PHONE_CFG" 2>/dev/null)"
fi
if [ "$(status_of controlplane.chiefd.phone)" = 'WARN' ]; then
  ok "AC3: after --phone-off the row is off (WARN) again"
else
  bad "AC3 after --phone-off: row=$(row_of controlplane.chiefd.phone)"
fi

# The flag refusals: the phone flags write, --status and --uninstall do not (AC2).
for combo in '--phone-sid ops-1 --status' '--status --phone-sid ops-1' \
  '--phone-off --status' '--status --phone-off' \
  '--phone-sid ops-1 --uninstall' '--uninstall --phone-sid ops-1' \
  '--phone-off --uninstall' '--uninstall --phone-off' \
  '--phone-sid ops-1 --phone-off'; do
  run_setup $combo
  if [ "$RC" -eq 64 ]; then
    ok "AC2: 'setup.sh $combo' exits 64"
  else
    bad "AC2 refusal 'setup.sh $combo': rc=$RC"
  fi
done

# --uninstall clears the setting and leaves the run journal alone (AC2).
reset_state
phone_seed '{"schema": 1, "linear_sync": true, "phone_sid": "to-uninstall"}'
run_setup --uninstall
if [ "$RC" -eq 0 ] && [ "$(jq -r 'has("phone_sid")' "$PHONE_CFG" 2>/dev/null)" = 'false' ]; then
  ok "AC2: --uninstall clears phone_sid"
else
  bad "AC2 --uninstall: rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
fi
if [ "$(jq -r '.linear_sync' "$PHONE_CFG" 2>/dev/null)" = 'true' ]; then
  ok "AC2: --uninstall keeps every other key of the project config"
else
  bad "AC2 --uninstall key loss: $(cat "$PHONE_CFG" 2>/dev/null)"
fi
if journal_intact; then
  ok "AC2: --uninstall cleared the setting and never touched the run journal (SPEC-043 M9)"
else
  bad "AC2 --uninstall touched the journal"
fi

# An explicit clear removes the key in EVERY state it can be in: a number, a
# null, an empty string, an unusable sid. `configured` is not the only arm
# (SPEC-064 AC2) — the row goes from FAIL to WARN and the install exits 0.
for junk in '{"schema": 1, "linear_sync": true, "phone_sid": 42}' \
  '{"schema": 1, "linear_sync": true, "phone_sid": null}' \
  '{"schema": 1, "linear_sync": true, "phone_sid": ""}' \
  '{"schema": 1, "linear_sync": true, "phone_sid": "not a usable sid"}'; do
  reset_state
  phone_seed "$junk"
  run_setup --phone-off
  if [ "$RC" -eq 0 ] && [ "$(jq -r 'has("phone_sid")' "$PHONE_CFG" 2>/dev/null)" = 'false' ]; then
    ok "AC2: --phone-off clears the key from '$junk'"
  else
    bad "AC2 --phone-off on '$junk': rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
  fi
  if [ "$(jq -r '.linear_sync' "$PHONE_CFG" 2>/dev/null)" = 'true' ]; then
    ok "AC2: the clear from '$junk' keeps linear_sync"
  else
    bad "AC2 --phone-off key loss on '$junk': $(cat "$PHONE_CFG" 2>/dev/null)"
  fi
  if [ "$(status_of controlplane.chiefd.phone)" = 'WARN' ]; then
    ok "AC2: after clearing '$junk' the row is off (WARN), not FAIL"
  else
    bad "AC2 row after clearing '$junk': $(row_of controlplane.chiefd.phone)"
  fi
  reset_state
  phone_seed "$junk"
  run_setup --uninstall
  if [ "$RC" -eq 0 ] && [ "$(jq -r 'has("phone_sid")' "$PHONE_CFG" 2>/dev/null)" = 'false' ]; then
    ok "AC2: --uninstall clears the key from '$junk'"
  else
    bad "AC2 --uninstall on '$junk': rc=$RC cfg=$(cat "$PHONE_CFG" 2>/dev/null)"
  fi
done

# A config the writer cannot read is a NAMED refusal, never a quiet pass: the
# verb exits 2, names the file's own reading, and writes nothing.
for unreadable in '{ not json' '[]'; do
  reset_state
  phone_seed "$unreadable"
  CFG_B=$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')
  run_setup --phone-off
  if [ "$RC" -eq 2 ] && [ "$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')" = "$CFG_B" ] &&
    grep -qF -e 'cannot write the phone setting' <<<"$OUT"; then
    ok "AC2: --phone-off on '$unreadable' refuses by name, exits 2, and writes nothing"
  else
    bad "AC2 --phone-off on '$unreadable': rc=$RC wrote=$(
      [ "$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')" = "$CFG_B" ] && echo no || echo yes) out=$(
      printf '%s\n' "$OUT" | grep -iE 'phone|refus' | tr '\n' '|')"
  fi
  run_setup --uninstall
  if [ "$RC" -eq 2 ] && [ "$(cksum "$PHONE_CFG" | awk '{print $2"-"$3}')" = "$CFG_B" ]; then
    ok "AC2: --uninstall on '$unreadable' refuses by name, exits 2, and writes nothing"
  else
    bad "AC2 --uninstall on '$unreadable': rc=$RC"
  fi
done

# AC4 end-to-end: the install's own write is what restarts chiefd — a setting
# that moves restarts it once with nothing else to write, and an unchanged
# re-run restarts nothing (the CP_PHONE_CHANGED flag is set by cp_phone_apply,
# not by the test).
reset_state
run_setup
: >"$SYSTEMCTL_LOG"
run_setup --phone-sid ops-ac4-1
if [ "$RC" -eq 0 ] &&
  [ "$(grep -c 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG")" = '1' ]; then
  ok "AC4: an install that moves the setting restarts chiefd exactly once"
else
  bad "AC4 setting-change install: rc=$RC restarts=$(
    grep -c 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG") log=$(tr '\n' '|' <"$SYSTEMCTL_LOG")"
fi
if [ "$(phone_cfg)" = 'ops-ac4-1' ]; then
  ok "AC4: the install left the new sid in the setting"
else
  bad "AC4 install setting: $(cat "$PHONE_CFG" 2>/dev/null)"
fi
: >"$SYSTEMCTL_LOG"
run_setup
if [ "$RC" -eq 0 ] && ! grep -qF -e 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG"; then
  ok "AC4: an unchanged re-run of the install restarts nothing"
else
  bad "AC4 unchanged install restarted: rc=$RC log=$(tr '\n' '|' <"$SYSTEMCTL_LOG")"
fi
: >"$SYSTEMCTL_LOG"
run_setup --phone-off
if [ "$RC" -eq 0 ] &&
  [ "$(grep -c 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG")" = '1' ]; then
  ok "AC4: --phone-off on a configured channel moves the setting and restarts once"
else
  bad "AC4 --phone-off install: rc=$RC restarts=$(
    grep -c 'restart dev-team-chiefd.service' "$SYSTEMCTL_LOG")"
fi
reset_state

# The broken row states: a FAIL that names its cause, inside the AC12 contract.
for broken in '{"schema": 1, "phone_sid": 42}' '{ not json' '[]' \
  '{"schema": 1, "phone_sid": "not a usable sid"}'; do
  reset_state
  phone_seed "$broken"
  run_setup --status
  if [ "$RC" -eq 2 ] && [ "$(status_of controlplane.chiefd.phone)" = 'FAIL' ]; then
    ok "AC3: '$broken' is a broken channel — the row FAILs and the run exits 2"
  else
    bad "AC3 broken state '$broken': rc=$RC row=$(row_of controlplane.chiefd.phone)"
  fi
  if [ -n "$(row_of controlplane.chiefd.phone)" ] &&
    ! row_of controlplane.chiefd.phone | grep -qF 'broken — :'; then
    ok "AC3: the broken row names its cause"
  else
    bad "AC3 broken cause unnamed: $(row_of controlplane.chiefd.phone)"
  fi
done
reset_state
phone_seed '{"schema": 1, "phone_sid": "ops-session-1"}'
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.phone)" = 'PASS' ]; then
  ok "AC3: a configured channel keeps the AC12 exit at 0 (no FAIL row)"
else
  bad "AC3 configured exit: rc=$RC row=$(row_of controlplane.chiefd.phone)"
fi
reset_state
run_setup --status
if [ "$RC" -eq 0 ] && [ "$(status_of controlplane.chiefd.phone)" = 'WARN' ]; then
  ok "AC3: the off row keeps the AC12 exit at 0 too (WARN is not a FAIL)"
else
  bad "AC3 off exit: rc=$RC row=$(row_of controlplane.chiefd.phone)"
fi
reset_state

# ---- 12. the record-and-render pair is shared, not copied -------------------

if bash "$PLUGIN_ROOT/skills/doctor/doctor.sh" --only version.triplet >/dev/null 2>&1; then
  ok "doctor renders through the shared pair after the extract (rc 0)"
else
  RC=$?
  if [ "$RC" -eq 1 ]; then
    ok "doctor renders through the shared pair after the extract (rc 1 = WARN)"
  else
    bad "doctor --only version.triplet rc=$RC after the record-status extract"
  fi
fi
DOCT=$(bash "$PLUGIN_ROOT/skills/doctor/doctor.sh" --only version.triplet 2>&1)
case "$DOCT" in
  *'pass /'*'warn /'*'fail /'*'skip'*) ok "the doctor footer keeps the shared format" ;;
  *) bad "the doctor footer changed: $(printf '%s\n' "$DOCT" | tail -n 1)" ;;
esac

echo
echo "Results: $PASS passed, $FAIL failed"
# The labels print last so a red run is self-diagnosing inside the runner's
# 20-line tail (CDT-620 T2). Nothing prints on a green run.
if [ "$FAIL" -ne 0 ]; then printf 'FAILED CHECKS:\n%b' "$FAILED_LABELS"; fi
[ "$FAIL" -eq 0 ]
RC=$?
echo "VERIFY exit=$RC"
kill "$LIVED" 2>/dev/null || true
exit "$RC"
