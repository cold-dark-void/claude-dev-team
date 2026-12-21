#!/usr/bin/env bash
# CDT-887 — the committed leak proof (SPEC-061 AC2/AC4).
#
#   bash control-plane/leak-test.sh
#
# Three parts, one duty: a test that starts a process stops it on every exit
# path, and the suite leaves nothing behind.
#
#   P1 — the suite in its own process group: run `bash control-plane/test.sh`
#        under setsid, then scan the residue: the M2 pattern
#        `pgrep -f 'chief-needs\..*/chiefd'` must print nothing, the CDT-883
#        fake-host marker must be unclaimed, and no process may remain in the
#        suite's own process group. The suite's exit code is reported, never
#        the verdict — this test judges the residue, not the lanes.
#   P2 — the fail path of the shared lane trap: source the lanes' own
#        test-shots-lib.sh, start a chiefd with it, and exit nonzero while
#        chiefd is live; the trap must stop the server's process group and
#        only then remove $WORK.
#   P3 — the signal path of a real lane: run a chiefd lane under setsid,
#        SIGTERM the lane while its chiefd serves (into the lane's group —
#        the setsid'd chiefd rides its own, so only the trap can reach it),
#        and assert the chiefd dies with the lane and $WORK goes with it.
#
# Red/green (AC4): on the pre-fix tree P1 names the leaked fake hosts and
# chiefd servers the 2026-12-20 incident counted, P2 cannot source the trap
# helper (it does not exist), and P3 finds the chiefd the lane's rm -rf trap
# left alive.
#
# Exit: 0 = every part clean; 1 = a leftover was named; 2 = the proof cannot
# run (no git checkout, no setsid, a lane that never served).
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
WEB="$HERE/cmd/chiefd/web"
FAILS=0

row() { printf '%-4s %s%s\n' "$2" "$1" "${3:+ — $3}"; }
pass() { row "$1" PASS; }
fail() { row "$1" FAIL "$2"; FAILS=$((FAILS + 1)); }

command -v setsid >/dev/null 2>&1 || { echo "leak-test: setsid is absent" >&2; exit 2; }
[ -n "$ROOT" ] || { echo "leak-test: no git checkout at $HERE" >&2; exit 2; }

# kill_group <pid> <sig> — signal the whole group of a setsid'd child.
# /bin/kill: the bash builtin resolves a pid that matches a job number as a
# job spec and fails with "No such process".
kill_group() { /bin/kill "-$2" -- "-$1" 2>/dev/null; }
# COPY-ACCEPTED: divergence-expected — the lib's chiefd_kill_group (the
# canonical definition in cmd/chiefd/web/test-shots-lib.sh) kills the group
# only when the pid leads it, because the lanes' chiefd rides the lane's
# group pre-fix and a lane must never kill the lane. This proof's targets are
# its OWN setsid'd children — always group leaders, always safe to group-kill
# — and it runs standalone on the pre-fix tree, where the lib helper does not
# exist. Sourcing the lib here is impossible anyway: its row() printer would
# overwrite this script's own row()/counters.

# pids_matching <pattern> — sorted pids of this box's processes matching the
# pgrep pattern.
pids_matching() { pgrep -f "$1" 2>/dev/null | sort; }

# appeared_since <baseline pids> <pattern> — the pids matching the pattern
# that were NOT in the baseline: processes born inside our window. Suites
# running concurrently in other worktrees have their processes in the
# baseline, so their lanes cannot make this proof fail. Residual: a suite
# STARTED inside our window on another tree counts as ours — concurrent
# suites on this box are the operator's to stagger.
appeared_since() {
  comm -13 <(printf '%s\n' "$1" | sed '/^$/d') \
    <(pids_matching "$2" | sed '/^$/d') | tr '\n' ' '
}

# ---------------------------------------------------------------------------
echo "== P1 — the suite in its own process group, then the residue scan"

# Window baselines for the residue scans (attribution, see appeared_since).
PRE_CHIEFD=$(pids_matching 'chief-needs\..*/chiefd')
PRE_FAKE=$(pids_matching 'CDT883_TEST_TRANSCRIPT')

SUITE_LOG=$(mktemp "${TMPDIR:-/tmp}/cdt887-leak-suite.XXXXXX")
setsid bash "$HERE/test.sh" >"$SUITE_LOG" 2>&1 &
SUITE=$!
# The suite is minutes long (Go lane + six lanes); the bound is generous and
# every path out of this loop carries the deadline.
DEADLINE=$((SECONDS + 2700))
while kill -0 "$SUITE" 2>/dev/null && [ "$SECONDS" -lt "$DEADLINE" ]; do
  sleep 1
done
if kill -0 "$SUITE" 2>/dev/null; then
  fail "the suite finishes" "the suite outlived the 45 min bound — killing the group"
  kill_group "$SUITE" KILL
  SUITE_RC=124
else
  wait "$SUITE" 2>/dev/null
  SUITE_RC=$?
fi
row "the suite ran (exit $SUITE_RC — reported, not the verdict)" PASS \
  "log: $SUITE_LOG"

# The M2 pattern, verbatim. The scan counts only chiefd servers BORN in our
# suite's window (baseline diff) — the proof judges this suite, not a
# concurrent worktree's lanes.
LEAKED_CHIEFD=$(appeared_since "$PRE_CHIEFD" 'chief-needs\..*/chiefd')
if [ -n "${LEAKED_CHIEFD% }" ]; then
  fail "pgrep -f 'chief-needs\\..*/chiefd' prints nothing" \
    "leaked chiefd pids: $LEAKED_CHIEFD ($(ps -o args= -p \
      "$(printf '%s' "${LEAKED_CHIEFD% }" | tr ' ' ',')" 2>/dev/null \
      | head -2 | tr '\n' ' '))"
else
  pass "pgrep -f 'chief-needs\\..*/chiefd' prints nothing"
fi

# The CDT-883 fake-host shells — the incident's 4 `sh -c read a; read b;
# read c; sed -n '4p' "$CDT883_TEST_TRANSCRIPT" …` survivors. The marker is
# inside the script argv, so pgrep -f names them. Window-scoped like above.
LEAKED_FAKE=$(appeared_since "$PRE_FAKE" 'CDT883_TEST_TRANSCRIPT')
if [ -n "${LEAKED_FAKE% }" ]; then
  fail "no CDT-883 fake-host shell survives" \
    "leaked fake-host pids: $LEAKED_FAKE"
else
  pass "no CDT-883 fake-host shell survives"
fi

# No process started by the suite remains in the suite's process group. The
# suite's grandchildren that stayed in the group (lanes, the Go lane's test
# binaries) die with it; a survivor names a stop that missed.
GROUP_LEFT=$(ps -eo pid=,pgid=,args= | awk -v g="$SUITE" '$2 == g {print $1}')
if [ -n "$GROUP_LEFT" ]; then
  fail "no process remains in the suite's process group" \
    "pids: $(printf '%s' "$GROUP_LEFT" | tr '\n' ' ')"
else
  pass "no process remains in the suite's process group"
fi

# ---------------------------------------------------------------------------
echo "== P2 — the fail path of the shared lane trap"

# The harness sources the lanes' own library and wears the lane's shape.
# The chiefd spawn and the pid report are plain-shell so the harness runs on
# the pre-fix tree too; the trap install is the lane library's API, absent
# there — the harness then exits 3 with the server live, the path that on
# the pre-fix tree left chiefd running over a deleted $WORK.
HDIR=$(mktemp -d "${TMPDIR:-/tmp}/cdt887-leak-harness.XXXXXX")
HARNESS="$HDIR/harness.sh"
cat >"$HARNESS" <<'HARNESS'
set -uo pipefail
# args: <test-shots-lib.sh> <port> <control-plane dir>
. "$1"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-needs.XXXXXX") || exit 2
if ! ( cd "$3" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd ) \
  >"$WORK/build.log" 2>&1; then
  echo "build failed" >&2
  exit 2
fi
"$WORK/chiefd" -addr "127.0.0.1:$2" -db "$WORK/journal.db" >"$WORK/chiefd.log" 2>&1 &
CHIEFD_PID=$!
# Bounded readiness: report the pid only once the API answers. The random
# port can collide with a concurrent suite's lane (this box runs worktree
# suites side by side), so the serve attempt is retried onto a probed-free
# port: three attempts, each with its own deadline.
READY=0
ATTEMPT=0
while [ "$ATTEMPT" -lt 3 ] && [ "$READY" != "1" ]; do
  ATTEMPT=$((ATTEMPT + 1))
  [ "$ATTEMPT" -gt 1 ] && {
    PORT=""
    probe=0
    while [ "$probe" -lt 8 ] && [ -z "$PORT" ]; do
      probe=$((probe + 1))
      cand=$((24000 + (RANDOM % 900)))
      ( exec 3<>"/dev/tcp/127.0.0.1/$cand" ) 2>/dev/null || PORT=$cand
    done
    [ -n "$PORT" ] || { echo "no free port" >&2; exit 2; }
    "$WORK/chiefd" -addr "127.0.0.1:$PORT" -db "$WORK/journal.db" \
      >"$WORK/chiefd.log" 2>&1 &
    CHIEFD_PID=$!
  }
  DEADLINE=$((SECONDS + 20))
  while [ "$SECONDS" -lt "$DEADLINE" ]; do
    curl -fsS -o /dev/null "http://127.0.0.1:${PORT:-$2}/v1/runs" 2>/dev/null \
      && { READY=1; break; }
    kill -0 "$CHIEFD_PID" 2>/dev/null || break
    sleep 0.2
  done
  if [ "$READY" != "1" ] && [ "$ATTEMPT" -lt 3 ]; then
    /bin/kill -KILL "$CHIEFD_PID" 2>/dev/null
    wait "$CHIEFD_PID" 2>/dev/null
  fi
done
if [ "$READY" != "1" ]; then
  echo "chiefd died: $(cat "$WORK/chiefd.log" 2>/dev/null)" >&2
  exit 2
fi
echo "PID=$CHIEFD_PID WORK=$WORK"
# The lane library's cleanup trap — the API the fix adds. The fail path:
# the lane dies while the server is live; the trap must stop the chiefd
# BEFORE removing $WORK.
chiefd_install_trap
exit 3
HARNESS
HPORT=$((24000 + (RANDOM % 900)))
HOUT=$(bash "$HARNESS" "$WEB/test-shots-lib.sh" "$HPORT" "$HERE" 2>/dev/null)
HRC=$?
if [ "$HRC" != "3" ] || [ -z "$HOUT" ]; then
  fail "the fail-path harness runs" "rc=$HRC out=${HOUT:-none} (chiefd build/serve failed)"
else
  HPID=${HOUT#PID=}; HPID=${HPID%% *}
  HWORK=$(printf '%s' "$HOUT" | sed -n 's/.*WORK=//p')
  DEADLINE=$((SECONDS + 15))
  while kill -0 "$HPID" 2>/dev/null && [ "$SECONDS" -lt "$DEADLINE" ]; do sleep 0.2; done
  if kill -0 "$HPID" 2>/dev/null; then
    fail "a lane failure stops the chiefd on the trap path" \
      "chiefd pid $HPID (the harness's fail path) is alive"
    kill -KILL "$HPID" 2>/dev/null
  else
    pass "a lane failure stops the chiefd on the trap path"
  fi
  if [ -n "$HWORK" ] && [ -d "$HWORK" ]; then
    fail "the trap removes the lane's WORK dir" "$HWORK survived"
    rm -rf "$HWORK"
  else
    pass "the trap removes the lane's WORK dir"
  fi
fi
rm -rf "$HDIR"

# ---------------------------------------------------------------------------
echo "== P3 — the signal path of a real lane"

PRE_SHELL=$(pids_matching "${TMPDIR:-/tmp}/chief-shell\..*/chiefd -addr")
setsid bash "$WEB/test-chief-shell.sh" >/dev/null 2>&1 &
LANE=$!
LPID=""
DEADLINE=$((SECONDS + 180))
while [ "$SECONDS" -lt "$DEADLINE" ]; do
  # ` -addr` pins the served chiefd: the lane's own `go build -o
  # /tmp/chief-shell.*/chiefd` command line matches the bare path pattern.
  # Window-scoped: only a chiefd BORN in this window (not a concurrent
  # worktree lane's) is a signal target.
  LPID=$(appeared_since "$PRE_SHELL" \
    "${TMPDIR:-/tmp}/chief-shell\..*/chiefd -addr" | awk '{print $1; exit}')
  [ -n "$LPID" ] && break
  kill -0 "$LANE" 2>/dev/null || break
  sleep 0.2
done
if [ -z "$LPID" ]; then
  fail "the lane serves a chiefd to signal against" \
    "no chief-shell chiefd appeared in 180 s (the lane needs the go toolchain)"
  kill_group "$LANE" KILL
else
  LWORK=$(ps -o args= -p "$LPID" 2>/dev/null | awk '{print $1}')
  LWORK=${LWORK%/*}
  # Signal the lane shell pid only. The fixed lane rides its chiefd in its
  # own group, so nothing but the lane's trap can reach the chiefd; the
  # pre-fix lane shares its group with chiefd, so a group signal would kill
  # the leak directly and never exercise the trap.
  /bin/kill -TERM -- "$LANE"
  wait "$LANE" 2>/dev/null
  DEADLINE=$((SECONDS + 15))
  while kill -0 "$LPID" 2>/dev/null && [ "$SECONDS" -lt "$DEADLINE" ]; do
    sleep 0.2
  done
  if kill -0 "$LPID" 2>/dev/null; then
    fail "SIGTERM to a serving lane stops its chiefd" \
      "chiefd pid $LPID survived the lane's TERM trap"
    kill_group "$LPID" KILL
  else
    pass "SIGTERM to a serving lane stops its chiefd"
  fi
  if [ -n "$LWORK" ] && [ -d "$LWORK" ]; then
    fail "SIGTERM to a serving lane removes its WORK dir" "$LWORK survived"
    rm -rf "$LWORK"
  else
    pass "SIGTERM to a serving lane removes its WORK dir"
  fi
fi

# ---------------------------------------------------------------------------
if [ "$FAILS" != "0" ]; then
  echo "leak-test: $FAILS row(s) FAILED"
  exit 1
fi
echo "leak-test: the suite left no leaked chiefd, no fake host, no live scope process"
exit 0
