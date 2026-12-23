#!/usr/bin/env bash
# CDT-908 — the post-release watch's self-deploy leg (SPEC-063 § "### CDT-908",
# AC1–AC6).
#
# The one command the spec's Verify grammar admits for these proofs. Three kinds
# of row run here:
#
#   * AC1's shell proof — skills/control-plane/setup.sh started under the unit's
#     exact service PATH resolves a tool that exists only in a login-only
#     directory (the lookup is setup.sh's own, so no Go fixture can make it);
#   * AC3's proof in a real systemd user manager — a child started with
#     `systemd-run --user` outside a throwaway unit with
#     `KillMode=control-group` runs to completion across a restart of that unit,
#     and a plain fork of that unit does not;
#   * the Go pins over the shared isolated record root (suite-env.sh): the
#     service-PATH tool resolution, the transient-unit argv, the deploy log and
#     the exit stamp, the 60 s fast fail, the external deploy, and the closed
#     outcome set the Chief UI pairs.
#
# Every unit this lane writes is named dev-team-cdt908-* and is stopped, removed,
# and reloaded by the trap. The lane never reads, starts, stops, restarts, or
# removes dev-team-chiefd.service, never opens the live journal, and never runs
# skills/control-plane/setup.sh against the live install.
#
#   bash control-plane/test-cdt908-self-deploy.sh
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools; 77 = no go toolchain (the shared suite-env skip).
#
# The row ledger and the go-test runner are the shared ones (suite-env.sh +
# suite-go-rows.sh, CDT-846/SPEC-055 AC6, CDT-892): every selector must report
# `--- PASS:` for each proof it names.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE="$HERE"
ROOT=$(CDPATH= cd -- "$HERE/.." && pwd)
# shellcheck source=suite-env.sh
. "$HERE/suite-env.sh"
# shellcheck source=suite-go-rows.sh
. "$HERE/suite-go-rows.sh"

ROWFMT='%-4s %-56s %-26s %s\n'
# The unit's service PATH, verbatim from SPEC-063 § "CDT-908 service PATH,
# cgroup, log, and external deploy": no /usr/sbin, no $HOME/bin.
UNIT_PATH='/home/devteam/.grok/bin:/home/devteam/.local/bin:/usr/local/bin:/usr/bin'
# The throwaway pair: the parent stands in for dev-team-chiefd.service, the
# child for the deploy child the seam starts.
PARENT_UNIT='dev-team-cdt908-parent.service'
CHILD_UNIT='dev-team-cdt908-child.service'
ENV_UNIT='dev-team-cdt908-env.service'
# The Go integration pin's unit (TestTheDeployChildStartsInARealTransientUnit):
# the lane stops it too, so a killed lane leaves no unit behind.
GO_UNIT='dev-team-chief-deploy-v0.0.0-cdt908.service'
PROBE_HOME=''

lane_cleanup() {
  local u
  for u in "$CHILD_UNIT" "$PARENT_UNIT" "$ENV_UNIT" "$GO_UNIT"; do
    systemctl --user stop "$u" >/dev/null 2>&1 || :
    rm -f "$HOME/.config/systemd/user/$u" >/dev/null 2>&1 || :
  done
  systemctl --user daemon-reload >/dev/null 2>&1 || :
  [ -n "$PROBE_HOME" ] && rm -rf "$PROBE_HOME" >/dev/null 2>&1
  return 0
}

suite_env_prepare cdt908-self-deploy
suite_rows_init cdt908-self-deploy
trap lane_cleanup EXIT
case "$DEVTEAM_MROOT" in
  "$SUITE_TMP"/*) row ISO "the lane's record root is a temp tree, not the live root" "" PASS ;;
  *) row ISO "the lane's record root is a temp tree, not the live root" \
    "$DEVTEAM_MROOT is outside $SUITE_TMP" FAIL ;;
esac
case "$DEVTEAM_MROOT" in
  "$ROOT"*) row ISO "the lane writes nothing under the repository record root" \
    "$DEVTEAM_MROOT" FAIL ;;
  *) row ISO "the lane writes nothing under the repository record root" "" PASS ;;
esac

# --- AC1: setup.sh resolves its tools with no login shell --------------------

# The fixture: a HOME whose bin/ carries the deploy's container build binary, and
# a PATH equal to the unit's service PATH — the pair the live chiefd's deploy
# child starts with.
PROBE_HOME=$(mktemp -d "${TMPDIR:-/tmp}/cdt908-home.XXXXXX") || die "no temp HOME"
mkdir -p "$PROBE_HOME/bin"
printf '#!/bin/sh\necho fake-docker\n' > "$PROBE_HOME/bin/docker"
chmod 755 "$PROBE_HOME/bin/docker"

# cp908_probe <args…> runs one command with the unit's PATH and the fixture HOME,
# with skills/control-plane/units.sh sourced from the checkout.
cp908_probe() {
  HOME="$PROBE_HOME" PATH="$UNIT_PATH" bash -c '
    set -euo pipefail
    cd "$1"
    shift
    # shellcheck source=skills/lib/portable.sh
    . skills/lib/portable.sh
    # shellcheck source=skills/control-plane/units.sh
    . skills/control-plane/units.sh
    # The snippet is lane-owned text, never input; the fixture travels in
    # the environment (HOME, PATH).
    eval "$*"
  ' _ "$ROOT" "$1"
}

if cp908_probe "command -v docker" >/dev/null 2>&1; then
  row AC1 "the unit PATH alone resolves no docker (the CDT-908 defect)" \
    "$(cp908_probe "command -v docker" 2>/dev/null)" FAIL
else
  row AC1 "the unit PATH alone resolves no docker (the CDT-908 defect)" \
    "command not found" PASS
fi

if resolved=$(cp908_probe "cp_extend_path && command -v docker" 2>/dev/null); then
  if [ "$resolved" = "$PROBE_HOME/bin/docker" ]; then
    row AC1 "cp_extend_path resolves the login-only docker for setup.sh" \
      "$resolved" PASS
  else
    row AC1 "cp_extend_path resolves the login-only docker for setup.sh" \
      "$resolved" FAIL
  fi
else
  row AC1 "cp_extend_path resolves the login-only docker for setup.sh" \
    "the lookup refused" FAIL
fi

# AC1 names the whole list the install calls by name. Under the unit's PATH plus
# the extension every one of them resolves, docker from the login-only dir.
ac1_snippet='cp_extend_path
out=""
for t in docker go systemctl curl jq sqlite3 timeout bash git; do
  command -v "$t" >/dev/null 2>&1 || out="$out $t"
done
printf "%s\n" "$out"'
if ac1_missing=$(cp908_probe "$ac1_snippet" 2>/dev/null); then
  if [ -z "${ac1_missing// /}" ]; then
    row AC1 "every AC1-named tool resolves under the unit PATH plus cp_extend_path" \
      "docker go systemctl curl jq sqlite3 timeout bash git" PASS
  else
    row AC1 "every AC1-named tool resolves under the unit PATH plus cp_extend_path" \
      "no lookup for:${ac1_missing}" FAIL
  fi
else
  row AC1 "every AC1-named tool resolves under the unit PATH plus cp_extend_path" \
    "the probe refused" FAIL
fi

# A manual install runs under a login shell that already carries these dirs
# (~/.bashrc): the extension names an existing dir once, keeps the caller's
# precedence, and changes nothing else.
login_path="$PROBE_HOME/bin:/home/devteam/.grok/bin:/home/devteam/.local/bin:/usr/local/sbin:/usr/sbin:/usr/local/bin:/usr/bin:/bin"
if extended=$(HOME="$PROBE_HOME" PATH="$login_path" bash -c '
    set -euo pipefail
    cd "$1"
    # shellcheck source=skills/lib/portable.sh
    . skills/lib/portable.sh
    # shellcheck source=skills/control-plane/units.sh
    . skills/control-plane/units.sh
    cp_extend_path
    printf "%s\n" "$PATH"
  ' _ "$ROOT" 2>/dev/null); then
  once=$(printf '%s' "$extended" | tr ':' '\n' | grep -cxF "$PROBE_HOME/bin")
  if [ "$extended" = "$login_path" ] && [ "$once" = "1" ]; then
    row AC1 "a login-shell PATH is unchanged by cp_extend_path" \
      "no duplicate, no reorder" PASS
  else
    row AC1 "a login-shell PATH is unchanged by cp_extend_path" "$extended" FAIL
  fi
else
  row AC1 "a login-shell PATH is unchanged by cp_extend_path" "the probe refused" FAIL
fi

# setup.sh calls its tools by name, so the fix must sit in its startup block —
# before the first tool the script resolves.
startup_line=$(grep -n '^cp_extend_path$' "$ROOT/skills/control-plane/setup.sh" |
  head -n 1 | cut -d: -f1)
first_tool_line=$(grep -n '^\. "\$CP_SETUP_DIR/units\.sh"$' \
  "$ROOT/skills/control-plane/setup.sh" | head -n 1 | cut -d: -f1)
if [ -n "$startup_line" ] && [ -n "$first_tool_line" ] &&
  [ "$startup_line" -gt "$first_tool_line" ] &&
  [ "$(grep -c '^cp_extend_path$' "$ROOT/skills/control-plane/setup.sh")" = "1" ]; then
  row AC1 "setup.sh extends the PATH once, at startup" "line $startup_line" PASS
else
  row AC1 "setup.sh extends the PATH once, at startup" \
    "cp_extend_path at line ${startup_line:-none}, units.sh at line ${first_tool_line:-none}" FAIL
fi

# --- AC3: the deploy child outlives a restart of the unit it came from -------

if ! command -v systemd-run >/dev/null 2>&1 ||
  ! systemctl --user is-system-running >/dev/null 2>&1; then
  die "AC3 needs systemd-run and a running systemd user manager"
else
  log_dir="$SUITE_TMP/.claude/runs/chief/deploy"
  mkdir -p "$log_dir"
  inside_log="$SUITE_TMP/inside.log"
  child_log="$log_dir/v0.0.0.log"
  child_exit="$log_dir/v0.0.0.exit"
  fork_done="$SUITE_TMP/fork-started.marker"
  probe_script="$SUITE_TMP/probe-execstart.sh"
  cat > "$probe_script" <<'EOF'
#!/bin/sh
# The parent unit's whole job: start one plain fork (the pre-fix spawnDetached,
# inside the unit's cgroup) and one transient user scope (the shipped seam), then
# stay alive so the test can restart this unit while both are running.
# The restart re-runs this script; only the first run starts the probes, so the
# markers measure the processes the restart is meant to spare or kill.
if [ ! -f "$FORK_DONE" ]; then
  : > "$FORK_DONE" || exit 1
  ( sleep 20; printf 'inside-finished\n' >> "$INSIDE_LOG" ) &
  systemd-run --user --quiet --collect --unit="$CHILD_UNIT" \
    --property=StandardOutput=append:"$CHILD_LOG" \
    --property=StandardError=append:"$CHILD_LOG" \
    --setenv=CHIEF_DEPLOY_EXIT_FILE="$CHILD_EXIT" \
    -- sh -c 'code=0
( printf "child-started\n"; sleep 20; printf "child-finished\n" ) || code=$?
if [ -n "${CHIEF_DEPLOY_EXIT_FILE:-}" ]; then
  printf "%s\n" "$code" > "${CHIEF_DEPLOY_EXIT_FILE}" || :
fi
exit "$code"'
fi
printf 'parent-started\n' >> "$INSIDE_LOG"
sleep 40
EOF
  chmod 755 "$probe_script"
  unit_dir="$HOME/.config/systemd/user"
  mkdir -p "$unit_dir"
  cat > "$unit_dir/$PARENT_UNIT" <<EOF
[Unit]
Description=CDT-908 deploy-escape probe (throwaway, never chiefd)

[Service]
Type=simple
ExecStart=$probe_script
KillMode=control-group
Environment=INSIDE_LOG=$inside_log
Environment=CHILD_LOG=$child_log
Environment=CHILD_EXIT=$child_exit
Environment=CHILD_UNIT=$CHILD_UNIT
Environment=FORK_DONE=$fork_done
Environment=DISPLAY=
EOF
  systemctl --user daemon-reload || die "systemd daemon-reload refused"
  killmode=$(systemctl --user show "$PARENT_UNIT" -p KillMode --value 2>/dev/null)
  if [ "$killmode" = "control-group" ]; then
    row AC3 "the throwaway unit carries KillMode=control-group, like chiefd" \
      "$killmode" PASS
  else
    row AC3 "the throwaway unit carries KillMode=control-group, like chiefd" \
      "$killmode" FAIL
  fi
  systemctl --user start "$PARENT_UNIT" || die "the throwaway unit refused to start"
  parent_cgroup=$(systemctl --user show "$PARENT_UNIT" -p ControlGroup --value \
    2>/dev/null)
  child_cgroup=''
  waited=0
  while [ "$waited" -lt 5 ] && [ -z "$child_cgroup" ]; do
    child_cgroup=$(systemctl --user show "$CHILD_UNIT" -p ControlGroup --value \
      2>/dev/null)
    sleep 1
    waited=$((waited + 1))
  done
  if [ -n "$child_cgroup" ] && [ -n "$parent_cgroup" ] &&
    [ "$child_cgroup" != "$parent_cgroup" ]; then
    row AC3 "the child runs outside the parent unit's cgroup" \
      "$child_cgroup" PASS
  else
    row AC3 "the child runs outside the parent unit's cgroup" \
      "parent=$parent_cgroup child=$child_cgroup" FAIL
  fi
  # The restart that ships chiefd: KillMode=control-group signals every process
  # the unit started, and nothing in the transient scope.
  systemctl --user restart "$PARENT_UNIT" || die "the parent unit refused to restart"
  waited=0
  while [ "$waited" -lt 20 ] && ! grep -q child-finished "$child_log" 2>/dev/null; do
    sleep 1
    waited=$((waited + 1))
  done
  if grep -q child-started "$child_log" 2>/dev/null &&
    grep -q child-finished "$child_log" 2>/dev/null; then
    row AC3 "the child survives the parent unit's restart and runs to completion" \
      "$(wc -l < "$child_log" | tr -d ' ') lines in the deploy log" PASS
  else
    row AC3 "the child survives the parent unit's restart and runs to completion" \
      "$(tr '\n' ' ' < "$child_log" 2>/dev/null)" FAIL
  fi
  waited=0
  while [ "$waited" -lt 15 ] && [ ! -s "$child_exit" ]; do
    sleep 1
    waited=$((waited + 1))
  done
  if [ "$(cat "$child_exit" 2>/dev/null)" = "0" ]; then
    row AC2 "the child stamps its exit code where the leg reads it" "0" PASS
  else
    row AC2 "the child stamps its exit code where the leg reads it" \
      "$(cat "$child_exit" 2>/dev/null || echo 'no stamp')" FAIL
  fi
  # The fork's own 20 s window closed after the restart: a fork the kill had
  # spared would have written its completion line by now.
  sleep 3
  if grep -q inside-finished "$inside_log" 2>/dev/null; then
    row AC3 "a plain fork of the unit is killed by the same restart" \
      "the fork finished past the restart" FAIL
  else
    row AC3 "a plain fork of the unit is killed by the same restart" \
      "$(tr '\n' ' ' < "$inside_log" 2>/dev/null)no completion" PASS
  fi
  # AC1/AC3: the environment and working directory the seam hands the transient
  # unit resolve the checkout for real. A transient unit starts in $HOME, where
  # preflight.sh's checkout check reads no control-plane/go.mod and refuses with
  # rc=63 — so the unit names WorkingDirectory=<record root> and the
  # $DEVTEAM_CP_MROOT/$DEVTEAM_MROOT anchors, and reads what preflight.sh reads.
  env_log="$SUITE_TMP/child-env.log"
  rm -f "$env_log"
  systemd-run --user --quiet --collect --unit="$ENV_UNIT" \
    --property="WorkingDirectory=$ROOT" \
    --property="StandardOutput=append:$env_log" \
    --property="StandardError=append:$env_log" \
    --setenv="DEVTEAM_CP_MROOT=$ROOT" \
    --setenv="DEVTEAM_MROOT=$ROOT" \
    --setenv="PATH=$UNIT_PATH" \
    -- sh -c 'pwd
ls -f "$DEVTEAM_CP_MROOT/control-plane/go.mod"
printf "mroot=%s\n" "$DEVTEAM_MROOT"' || die "the throwaway env unit refused to start"
  waited=0
  while [ "$waited" -lt 15 ] && ! grep -q '^mroot=' "$env_log" 2>/dev/null; do
    sleep 1
    waited=$((waited + 1))
  done
  systemctl --user stop "$ENV_UNIT" >/dev/null 2>&1 || :
  if grep -qxF "$ROOT" "$env_log" 2>/dev/null &&
    grep -q 'control-plane/go.mod' "$env_log" 2>/dev/null &&
    grep -qxF "mroot=$ROOT" "$env_log" 2>/dev/null; then
    row AC1 "the transient unit's cwd and env resolve the checkout (rc 63 is gone)" \
      "cwd and anchors in the record root" PASS
  else
    row AC1 "the transient unit's cwd and env resolve the checkout (rc 63 is gone)" \
      "$(tr '\n' ' ' < "$env_log" 2>/dev/null)" FAIL
  fi
  # The shipped argv is the proof, not this hand-written pair: the Go pin starts
  # the child through startDetachedUnit and reads its log back.
  if [ -n "$GO" ]; then
    gorun AC3 chief "the production argv starts a real transient unit in the root" \
      'TestTheDeployChildStartsInARealTransientUnit' 180s
  fi

  # The log lands in the shape the leg names: <root>/.claude/runs/chief/deploy/
  # <version>.log.
  case "$child_log" in
    */.claude/runs/chief/deploy/v0.0.0.log)
      row AC2 "the deploy log path is the shape the leg names" \
        ".claude/runs/chief/deploy/v0.0.0.log" PASS ;;
    *) row AC2 "the deploy log path is the shape the leg names" "$child_log" FAIL ;;
  esac
fi

# --- the Go pins -------------------------------------------------------------

if [ -z "$GO" ]; then
  echo "cdt908-self-deploy: no go toolchain on PATH — the Go rows are skipped" >&2
else
  # AC1: every tool the deploy child needs resolves under the unit's exact PATH,
  # including a tool that exists only in a login-only directory; the spawn hands
  # the child that PATH; the preflight names what resolves nowhere.
  gorun AC1 chief "the deploy child resolves its tools under the service PATH" \
    'TestTheDeployChildFindsEveryToolUnderTheServicePath' 120s
  gorun AC1 chief "the spawn supplies the login-equivalent PATH" \
    'TestTheDeploySeamHandsTheChildALoginEquivalentPath' 120s
  gorun AC4 chief "the tool preflight names the unresolved tool" \
    'TestTheDeployToolPreflightNamesTheUnresolvedTool' 120s
  gorun AC1 chief "the tool policy names every tool AC1 names" \
    'TestTheDeployToolPolicyNamesEveryToolAC1Names' 120s
  gorun AC1 chief "the fallback tools are named with their fallbacks" \
    'TestTheNamedToolPreflightNamesTheUnresolvedFallbackTool' 120s
  gorun AC1 chief "one login-path policy pairs Go with units.sh" \
    'TestTheLoginPathPolicyPairsTheShellLookup' 120s
  gorun AC1 chief "no empty element lands in the child's PATH" \
    'TestTheLoginEquivalentPathNamesNoEmptyElement' 120s
  gorun AC1 chief "the spawn carries the checkout root into the child" \
    'TestTheDeploySpawnCarriesTheCheckoutRootIntoTheChild' 120s
  gorun AC4 chief "a probe past the bound names every required tool" \
    'TestTheToolPreflightBoundNamesEveryRequiredTool' 120s
  # AC4 (TL round 2): the probe runs on the leg's remaining window — a probe that
  # ignores the deadline is the 60 s bound unenforced.
  gorun AC4 chief "the probe ends on the leg's remaining deadline" \
    'TestTheToolPreflightHonoursTheLegsRemainingDeadline' 180s
  # AC2/AC3: the transient unit's argv, the deploy log, the exit stamp, and the
  # failed child's question naming the log and its tail.
  gorun AC2 chief "the child starts in a transient unit with the deploy log" \
    'TestTheDeploySpawnArgvStartsATransientUnitWithTheDeployLog' 120s
  gorun AC2 chief "the exit stamp is the record after the restart" \
    'TestTheDeployExitStampIsTheRecordAfterTheRestart' 120s
  gorun AC2 chief "the leg records the log and exit code and names the tail" \
    'TestThePostReleaseDeployRecordsTheChildLogAndExitCode' 180s
  # AC4: a deploy that cannot start asks on its own tick, spawns no setup.sh, and
  # leaves no run parked; its ask clears on the tool row (AC8).
  gorun AC4 chief "a deploy that cannot start fails fast and resumes its runs" \
    'TestThePostReleaseDeployFailsFastWhenTheDeployChildCannotStart' 180s
  # AC4 (TL round 2): the checkout and the probe share ONE budget — the probe gets
  # only the window the checkout left — and a checkout question never lands with a
  # run still parked (AC7).
  gorun AC4 chief "the tool probe gets only the budget the checkout left" \
    'TestThePostReleaseDeployAsksInsideTheBudgetTheCheckoutLeft' 180s
  gorun AC4 chief "a parked run is resumed before a checkout question" \
    'TestThePostReleaseDeployResumesAParkedRunBeforeACheckoutQuestion' 180s
  # AC5: an already-served release identity with no spawn row is an external
  # deploy — no suspend, no spawn, no resume.
  gorun AC5 chief "an external deploy suspends nothing and spawns nothing" \
    'TestThePostReleaseDeployTreatsAnAlreadyServedReleaseAsExternal' 180s
  gorun AC2 chief "an unreadable exit stamp fails closed and resumes first" \
    'TestThePostReleaseDeployFailsClosedOnAnUnreadableExitStamp' 180s
  # AC6: the new outcomes ride the closed repair kind, step set, and schema, and
  # the Chief UI words every one of them.
  gorun AC6 chief "the new deploy outcomes add no step, kind, or schema bump" \
    'TestTheNewDeployOutcomesAddNoStepNoKindAndNoSchemaBump' 120s
  gorun AC6 cmd/chiefd "the Chief UI words every deploy outcome" \
    'TestTheDeployOutcomeWordsPairTheClosedOutcomeSet' 180s
  gorun AC6 cmd/chiefd "the release step words pair the closed step set" \
    'TestThePostReleaseStepWordsPairTheClosedStepSet' 180s
  # The CDT-861 deploy legs the seam change must not disturb.
  gorun AC2 chief "the CDT-861 deploy pins stay green on the new seam" \
    'TestThePostReleaseDeploySuspendsEveryRunSpawnsSetupAndResumesThem|TestThePostReleaseDeployBlocksOnAVersionMismatchAndResumesFirst|TestThePostReleaseDeployQuestionClearsOnItsOwnCondition|TestTheSetupDeploySeamSpawnsDetachedWithTheTimeout' \
    300s
fi

echo "cdt908-self-deploy: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
