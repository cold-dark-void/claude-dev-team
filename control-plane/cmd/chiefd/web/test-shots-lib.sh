#!/usr/bin/env bash
# Shared helpers for the Chief UI's acceptance lanes (CDT-867, CDT-868, CDT-869,
# CDT-871). Sourced, never run. The caller owns its paths, its gates, and its
# rows; this file owns the readings the lanes would otherwise copy: the CSS
# declaration dump, the two byte-only PNG readings, the pinned capture run, and
# the row printer with the shell-proof shapes (has/hasnt/count_is/equals/
# section/body_of/in_body/out_of_body/go_body/in_go), the Esc arm the two
# overlay lanes pin (esc_close_arm), the DOM-dump reading-box extractor
# with its jq getter (pre_text/jq_r), and the served chiefd's lifecycle —
# one cleanup trap that kills the process group and keeps $WORK until the
# kill completes (chiefd_install_trap/chiefd_spawn_served/chiefd_stop,
# CDT-887 SPEC-061 AC1).
#
# The caller defines, before the first call:
#   IMAGE      the pinned conformance image (chief-conformance:cdt-714)
#   DOCKER_BIN the sanctioned docker client
#   IO         the lane's container-I/O folder (the capture logs land here)
#   ROWFMT     the row printf format (the lanes share one table shape)
#   PASS       the pass counter, started at 0
#   FAILS      the fail counter, started at 0
#   APP        the shipped page script, for the in_body/out_of_body readings
#
# The Go readings take their file as an argument, so the lane owns no more.

# row <ac> <check> <expected> <actual> <verdict> — one table row, and the lane's
# counters. A lane's own verdict word other than FAIL counts as a pass.
row() { # ac check expected actual verdict
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

# has <ac> <check> <file> <needle> — a fixed-string reading of one shipped file.
has() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the shipped text is present" "found" PASS
  else
    row "$1" "$2" "the shipped text is present" "absent: $4" FAIL
  fi
}

# hasnt <ac> <check> <file> <needle> — the reading's inverse.
hasnt() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the text stays out" "present: $4" FAIL
  else
    row "$1" "$2" "the text stays out" "absent" PASS
  fi
}

# count_is <ac> <check> <file> <needle> <n> — the needle lands exactly n times.
count_is() { # ac check file needle n
  local got
  got=$(grep -cF -- "$4" "$3")
  if [ "$got" = "$5" ]; then
    row "$1" "$2" "exactly $5" "$got" PASS
  else
    row "$1" "$2" "exactly $5" "$got" FAIL
  fi
}

# equals <ac> <check> <expected> <actual>
equals() { # ac check expected actual
  if [ "$3" = "$4" ]; then
    row "$1" "$2" "$3" "$4" PASS
  else
    row "$1" "$2" "$3" "$4" FAIL
  fi
}

# section <title> — the block's heading and its table header.
section() { printf '\n== %s\n' "$*"; printf "$ROWFMT" ac check expected actual result; }

# body_of <file> <func-name> — the shipped function, first line to its close.
body_of() {
  awk -v f="$2" '$0 ~ "^(async )?function "f"\\(" {g=1} g {print} g && /^\}/ {exit}' "$1"
}

# in_body <ac> <check> <func> <needle> — a pin on one shipped function of $APP,
# so a copy of the text elsewhere in the file cannot answer it.
in_body() { # ac check func needle
  if body_of "$APP" "$3" | grep -Fq -- "$4"; then
    row "$1" "$2" "in $3" "found" PASS
  else
    row "$1" "$2" "in $3" "absent: $4" FAIL
  fi
}

# out_of_body <ac> <check> <func> <needle> — the reading's inverse.
out_of_body() { # ac check func needle
  if body_of "$APP" "$3" | grep -Fq -- "$4"; then
    row "$1" "$2" "absent from $3" "present: $4" FAIL
  else
    row "$1" "$2" "absent from $3" "absent" PASS
  fi
}

# go_body <file> <func-name> — one Go func, first line to its closing brace.
go_body() {
  awk -v f="$2" '$0 ~ "^func .*"f"\\(" {g=1} g {print} g && /^}/ {exit}' "$1"
}

# esc_close_arm <file> — the shipped Esc arm that closes an open overlay in
# place: the arm's own body, from its guard line to its closing brace. The
# Needs-you lane and the Run-detail lane both read it (SPEC-056 ### CDT-871
# AC6), so the extraction ships here once and each lane keeps its own assertion.
esc_close_arm() {
  awk '/if \(isDetailOpen\(\) && !backThroughHistory\(\)\)/{f=1} f{print} f&&/^  \}/{exit}' "$1"
}

# pre_text <dump-file> <pre-id> — the hidden reading box's text out of a DOM
# dump: the staged driver's pinned <pre>, which the lane reads out of the dump,
# never off the screen. The Needs-you lane's driven block and answer-shot block
# share the extraction (SPEC-003 copy-extract).
pre_text() {
  sed -n "s/.*<pre id=\"$2\"[^>]*>\([^<]*\)<\/pre>.*/\1/p" "$1" | head -1
}

# jq_r <json> <program> — a `jq -r` reading of one JSON document that answers
# nothing on failure: an absent path prints empty and keeps the lane's row
# verdicts in play. The lane's getters bind their document and delegate here.
jq_r() { printf '%s' "$1" | command jq -r "$2" 2>/dev/null; }

# in_go <ac> <check> <file> <func> <needle> — a pin on one shipped Go func.
in_go() { # ac check file func needle
  if go_body "$3" "$4" | grep -Fq -- "$5"; then
    row "$1" "$2" "in $4" "found" PASS
  else
    row "$1" "$2" "in $4" "absent: $5" FAIL
  fi
}

# css_decls <sheet> — one "selector<TAB>declaration" line per declaration.
# Comments are stripped, and a nested block reads as "parent child" so a media
# or theme rule is tellable from the plain one.
css_decls() {
  awk '
    BEGIN { inc = 0; sel = ""; at = "" }
    {
      line = $0
      while (1) {
        if (inc) {
          e = index(line, "*/")
          if (e == 0) { line = ""; break }
          line = substr(line, e + 2); inc = 0
        }
        c = index(line, "/*")
        if (c == 0) break
        line = substr(line, 1, c - 1); inc = 1
      }
      gsub(/^[ \t]+|[ \t]+$/, "", line)
      if (line == "") next
      if (substr(line, length(line), 1) == "{") {
        head = substr(line, 1, length(line) - 1)
        gsub(/^[ \t]+|[ \t]+$/, "", head)
        if (substr(head, 1, 1) == "@") { at = head; next }
        sel = (sel == "" ? head : sel " " head); next
      }
      if (substr(line, length(line), 1) == "}") {
        if (sel != "") { sel = ""; next }
        at = ""; next
      }
      n = split(line, parts, ";")
      for (i = 1; i <= n; i++) {
        d = parts[i]
        gsub(/^[ \t]+|[ \t]+$/, "", d)
        if (d == "") continue
        print sel "\t" d
      }
    }' "$1"
}

ihdr() { # ihdr <png> -> "WxH" from the IHDR chunk; bytes only, never pixels
  local f=$1
  [ -f "$f" ] || { printf 'missing\n'; return 0; }
  od -An -tu1 -N24 "$f" | tr -s ' \n' ' ' \
    | awk '{w=$17*16777216+$18*65536+$19*256+$20; h=$21*16777216+$22*65536+$23*256+$24; print w"x"h}'
}

md5() { md5sum "$1" | awk '{print $1}'; }

# run_shot <staging-dir> <screen> <theme> <open> <container-user> — 0 when
# chromium left a capture. <open> is the page's own ?open= verb and may be empty
# for a screen the boot opens by itself. One attempt; the caller owns the single
# documented retry.
run_shot() {
  local sd=$1 scr=$2 th=$3 op=$4 us=$5
  local url="file:///work/index.html?theme=$th"
  [ -n "$op" ] && url="$url&open=$op"
  "$DOCKER_BIN" run --rm --network=none --user "$us" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size=1440,1043 --virtual-time-budget=3000 \
    --screenshot="/work/$scr-$th-cap.png" \
    "$url" >"$IO/$scr-$th.log" 2>&1
  [ -s "$sd/$scr-$th-cap.png" ]
}

# ---------------------------------------------------------------------------
# The served chiefd's lifecycle (CDT-887, SPEC-061 AC1). The lanes install ONE
# cleanup trap (EXIT, INT, TERM, HUP) the moment $WORK exists: it stops the
# lane's chiefd by its process group, waits for the exit, and only then removes
# $WORK — a die, a FAIL, or a signal between the spawn and the in-block stop
# leaves no chiefd and no directory torn out from under a live server.
# chiefd_spawn_served starts chiefd through setsid, so the pid is its own
# process-group leader: the group id is recorded as CHIEFD_PGID at spawn and
# the group kill reaches every process chiefd leaves behind — including after
# chiefd itself exits, the shape a kill-time `ps` lookup cannot see (CDT-887
# TL round 2).

# chiefd_kill_group <pgid> <sig> — signal a whole process group. The pgid is
# the one recorded at spawn (the spawned pid: setsid makes it the group
# leader), never re-derived at kill time — an exited leader answers no `ps`
# reading while its group members live, and those members are the leak.
# /bin/kill: the bash builtin resolves a pid that matches a job number as a
# job spec.
chiefd_kill_group() { /bin/kill "-$2" -- "-$1" 2>/dev/null; }

# chiefd_group_alive <pgid> — true while any member of the group lives. The
# `-pgid` probe answers both shapes at once: the leader alive, and the leader
# exited with members left (a process group outlives its leader).
chiefd_group_alive() { /bin/kill -0 -- "-$1" 2>/dev/null; }

# chiefd_target_kill <pid> <pgid> <sig> — signal the stop's target. With a
# recorded pgid (every chiefd_spawn_served spawn) the target is the group.
# With none, the caller tracked a bare pid that leads no group of its own — a
# spawn that skipped setsid — so the process is signalled alone: the `-pgid`
# form would answer ESRCH for a group that is not ours, and a kill that
# answers ESRCH leaves the child for chiefd_stop's `wait` to block on.
chiefd_target_kill() {
  if [ -n "$2" ]; then
    chiefd_kill_group "$2" "$3"
  else
    /bin/kill "-$3" "$1" 2>/dev/null
  fi
}

# chiefd_target_alive <pid> <pgid> — liveness of that same target: the group
# (any member, leader or not) when one is recorded, the process otherwise.
chiefd_target_alive() {
  if [ -n "$2" ]; then
    chiefd_group_alive "$2"
  else
    kill -0 "$1" 2>/dev/null
  fi
}

# chiefd_spawn_served <work> <port> <db> <log> [env assignments...] — start
# chiefd in its own process group, detached from the lane's, and record its pid
# in CHIEFD_PID and that group id in CHIEFD_PGID. setsid makes the spawned pid
# the group leader, so the pgid is the pid, and recording it at spawn is what
# lets the stop reach the group after chiefd exits. The remaining argv
# (DEVTEAM_MROOT=… form) lands as the command's own environment.
# CHIEFD_SPAWN_DIR, when set, is the working directory chiefd runs in (the
# record root the plugin seam resolves from).
chiefd_spawn_served() {
  local work=$1 port=$2 db=$3 log=$4
  shift 4
  # The pid must be the chiefd's: a `( cd … && setsid … ) &` subshell forks,
  # so $! is the subshell and the chiefd escapes the stop (CDT-887 P1 caught
  # exactly that leak). One backgrounded chain of execs keeps $! == chiefd.
  if [ -n "${CHIEFD_SPAWN_DIR:-}" ]; then
    setsid env "$@" sh -c 'cd "$1" && exec "$2/chiefd" -addr "127.0.0.1:$3" -db "$4"' \
      chiefd-spawn "$CHIEFD_SPAWN_DIR" "$work" "$port" "$db" >"$log" 2>&1 &
  else
    setsid env "$@" "$work/chiefd" -addr "127.0.0.1:$port" -db "$db" \
      >"$log" 2>&1 &
  fi
  CHIEFD_PID=$!
  CHIEFD_PGID=$CHIEFD_PID
}

# chiefd_free_port <lo> <hi> — a port the lane can own before it spawns. The
# served lanes pick a port at random; a port another chiefd still listens on —
# one an earlier lane run's stop leaked, hours ago — answers the readiness
# probe with its own journal, and the lane's served rows then read a
# stranger's serve while the lane's own journal gains nothing (the CDT-891 QA
# bounce-2 flake: the title row read `200 / 0` because the row was written
# into a deleted journal). The walk starts at a random port and answers the
# first whose TCP connect is refused — a live listener's connect succeeds —
# through bash's /dev/tcp, no tool beyond the shell the lanes run under.
chiefd_free_port() {
  local lo=$1 hi=$2 span p i=0
  # Two statements: the span's arithmetic must read lo and hi after the local
  # assignments land — one `local lo=… span=$((hi-lo+1))` line expands the
  # arithmetic before the assignments are made, and under the lanes' set -u
  # the function dies unbound.
  span=$((hi - lo + 1))
  p=$((lo + RANDOM % span))
  while [ "$i" -lt "$span" ]; do
    if ! (echo > "/dev/tcp/127.0.0.1/$p") 2>/dev/null; then
      printf '%s\n' "$p" || return 1
      return 0
    fi
    p=$((lo + (p - lo + 1) % span))
    i=$((i + 1))
  done
  return 1
}

# chiefd_wait_ready <port> — the served lanes' bounded start wait, with the
# one law that keeps the served rows the lane's own: a URL that answers while
# the spawned chiefd is already gone is a foreign server that holds the port,
# so READY stays 0 and the note names it instead of a serve the lane never
# made. The deadline is the lanes' own 20 s — no bound moves.
chiefd_wait_ready() {
  local port=$1 deadline
  deadline=$((SECONDS + 20))
  READY=0
  CHIEFD_READY_NOTE="chiefd never answered in 20 s"
  while [ "$SECONDS" -lt "$deadline" ]; do
    if curl -fsS -o /dev/null "http://127.0.0.1:$port/v1/runs" 2>/dev/null; then
      if chiefd_target_alive "$CHIEFD_PID" "$CHIEFD_PGID"; then
        READY=1
      else
        CHIEFD_READY_NOTE="a foreign chiefd holds port $port — the answers are not the lane's serve"
      fi
      return 0
    fi
    chiefd_target_alive "$CHIEFD_PID" "$CHIEFD_PGID" || return 0
    sleep 0.2
  done
}

# chiefd_stop — stop the lane's chiefd: SIGTERM to its recorded group, SIGKILL
# after a bounded wait, then reap the tracked pid. The group kill runs whether
# or not the tracked pid lives: the spawn leads its own group (setsid) and an
# exited chiefd can leave group members behind (CDT-887 TL). A caller that
# tracked a bare pid with no CHIEFD_PGID is stopped as a single process
# (chiefd_target_kill). Every wait carries its own deadline (SPEC-061).
chiefd_stop() {
  local pid=${CHIEFD_PID:-} pgid=${CHIEFD_PGID:-} deadline
  [ -n "$pid" ] || return 0
  chiefd_target_kill "$pid" "$pgid" TERM
  deadline=$((SECONDS + 10))
  while chiefd_target_alive "$pid" "$pgid" && [ "$SECONDS" -lt "$deadline" ]; do
    sleep 0.1
  done
  if chiefd_target_alive "$pid" "$pgid"; then
    chiefd_target_kill "$pid" "$pgid" KILL
    deadline=$((SECONDS + 5))
    while chiefd_target_alive "$pid" "$pgid" && [ "$SECONDS" -lt "$deadline" ]; do
      sleep 0.1
    done
  fi
  wait "$pid" 2>/dev/null
  CHIEFD_PID=""
  CHIEFD_PGID=""
  return 0
}

# chiefd_cleanup — the trap's body: stop the server, then remove $WORK.
chiefd_cleanup() {
  chiefd_stop
  [ -n "${WORK:-}" ] && rm -rf "$WORK"
  return 0
}

# chiefd_install_trap — the lane's one cleanup trap, installed the moment
# $WORK exists. A signal stops the server, removes $WORK, and ends the lane.
chiefd_install_trap() {
  trap 'chiefd_cleanup' EXIT
  trap 'chiefd_cleanup; trap - EXIT; exit 129' HUP
  trap 'chiefd_cleanup; trap - EXIT; exit 143' INT
  trap 'chiefd_cleanup; trap - EXIT; exit 143' TERM
}
