#!/usr/bin/env bash
# CDT-960 / SPEC-075 AC1-AC5: serve the target tree and drive its real pages.
# The driver and this lane stay in the invoking tree; --root selects only the
# product bytes built into chiefd and the seeder.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
SUITE_ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || SUITE_ROOT=""
ROOT=${CHIEF_E2E_ROOT:-$SUITE_ROOT}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --root)
      [ "$#" -ge 2 ] || { echo "test-chief-e2e: --root needs a directory" >&2; exit 64; }
      ROOT=$2
      shift 2
      ;;
    --root=*)
      ROOT=${1#--root=}
      shift
      ;;
    *)
      echo "test-chief-e2e: unknown argument: $1" >&2
      exit 64
      ;;
  esac
done
[ -n "$ROOT" ] || { echo "test-chief-e2e: no target root" >&2; exit 64; }
ROOT=$(CDPATH= cd -- "$ROOT" 2>/dev/null && pwd) || { echo "test-chief-e2e: bad root $ROOT" >&2; exit 64; }
PLANE="$ROOT/control-plane"
[ -d "$PLANE" ] || { echo "test-chief-e2e: $ROOT has no control-plane" >&2; exit 64; }

IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
# shellcheck source=./test-shots-lib.sh
. "$HERE/test-shots-lib.sh"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-e2e.XXXXXX") || exit 2
EXTERNAL_ARTIFACTS=${CHIEF_E2E_ARTIFACT_DIR:-}
if [ -n "$EXTERNAL_ARTIFACTS" ]; then
  ARTIFACT_DIR=$EXTERNAL_ARTIFACTS
  mkdir -p "$ARTIFACT_DIR" || exit 2
else
  ARTIFACT_DIR=$(mktemp -d "${TMPDIR:-/tmp}/chief-e2e-artifacts.XXXXXX") || exit 2
fi
IO="$WORK/io"
MROOT="$WORK/mroot"
HOME_DIR="$WORK/home"
SPAWN_DIR="$WORK/spawn"
DB="$WORK/journal.db"
mkdir -p "$IO" "$MROOT" "$HOME_DIR" "$SPAWN_DIR" "$WORK/bin" || exit 2
HOST_LOG="$WORK/host.log"
GUARD_LOG="$WORK/guard.log"
GUARD_READY="$WORK/guard.ready"
: > "$HOST_LOG" || exit 2
: > "$GUARD_LOG" || exit 2
CHIEFD_PID=""
CHIEFD_PGID=""
BROWSER_PID=""
GUARD_PID=""
BROWSER_NAME="chief-e2e-$$"
SUCCEEDED=0
guard_stop() {
  [ -n "$GUARD_PID" ] || return 0
  /bin/kill -TERM -- "-$GUARD_PID" 2>/dev/null || true
  local deadline=$((SECONDS + 5))
  while /bin/kill -0 -- "-$GUARD_PID" 2>/dev/null && [ "$SECONDS" -lt "$deadline" ]; do
    sleep 0.1
  done
  /bin/kill -KILL -- "-$GUARD_PID" 2>/dev/null || true
  wait "$GUARD_PID" 2>/dev/null || true
  GUARD_PID=""
  return 0
}
cleanup() {
  if [ -n "$BROWSER_NAME" ]; then
    timeout 5 "$DOCKER_BIN" rm -f "$BROWSER_NAME" >/dev/null 2>&1 || true
  fi
  if [ -n "$BROWSER_PID" ]; then
    /bin/kill -TERM -- "-$BROWSER_PID" 2>/dev/null || true
  fi
  chiefd_stop
  guard_stop
  if [ "$SUCCEEDED" -eq 1 ] && [ -z "$EXTERNAL_ARTIFACTS" ]; then
    rm -rf "$ARTIFACT_DIR"
  fi
  rm -rf "$WORK"
  return 0
}
trap cleanup EXIT
trap 'cleanup; trap - EXIT; exit 129' HUP
trap 'cleanup; trap - EXIT; exit 143' INT
trap 'cleanup; trap - EXIT; exit 143' TERM

die() { echo "chief-e2e: $*" >&2; exit 2; }
for TOOL in go jq curl sqlite3 timeout git tr; do
  command -v "$TOOL" >/dev/null 2>&1 || die "missing $TOOL"
done
NODE_MAJOR=$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null) || die "Node/WebSocket preflight failed: node is unavailable"
case "$NODE_MAJOR" in
  ''|*[!0-9]*) die "Node/WebSocket preflight failed: invalid Node version $NODE_MAJOR" ;;
esac
[ "$NODE_MAJOR" -ge 22 ] || die "Node/WebSocket preflight failed: Node >=22 is required for global WebSocket (found $NODE_MAJOR)"
node -e 'if (typeof WebSocket !== "function" || typeof fetch !== "function") process.exit(1)' \
  || die "Node/WebSocket preflight failed: global WebSocket/fetch is unavailable"
printf 'chief-e2e: Node/WebSocket preflight OK (Node %s)\n' "$NODE_MAJOR"
jq -e 'type == "array" and all(.[]; (.case | type == "string") and (.ticket | type == "string") and (.reason | type == "string") and (.match | type == "string") and (.match | length > 0))' \
  "$HERE/test-chief-e2e-known-fail.json" >/dev/null 2>&1 || die "invalid known-fail register"
node -e 'const fs = require("node:fs"); for (const entry of JSON.parse(fs.readFileSync(process.argv[1], "utf8"))) new RegExp(entry.match);' \
  "$HERE/test-chief-e2e-known-fail.json" >/dev/null 2>&1 || die "invalid known-fail regex"
[ -x "$DOCKER_BIN" ] || die "missing docker client $DOCKER_BIN"
"$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1 || die "missing $IMAGE"

if ! (cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd \
  && CGO_ENABLED=0 go build -o "$WORK/seed" ./cmd/chiefd/web/conformance/stream/live/seed \
  && CGO_ENABLED=0 go build -o "$WORK/journalctl" ./cmd/journalctl) \
  >"$WORK/build.log" 2>&1; then
  sed -n '1,30p' "$WORK/build.log" >&2
  die "chiefd or seeder build failed"
fi

SEED="$WORK/seed --db $DB"
$SEED --run E2E-FLOOD --kind run_claimed \
  --payload '{"owner":"node-agent-e2e","token":1,"ticket":"CDT-960-FLOOD","workflow":"orchestrate","model":"e2e-offline"}' \
  >"$WORK/seed.log" 2>&1 || die "flood claim failed"
$SEED --run E2E-FLOOD --kind run_started --payload '{"stall_limit_s":3600}' \
  >>"$WORK/seed.log" 2>&1 || die "flood start failed"
sqlite3 "$DB" "WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x < 600000)
  INSERT INTO events(ts,run_id,kind,payload_json)
  SELECT strftime('%Y-%m-%dT%H:%M:%SZ','now'),'E2E-FLOOD','heartbeat','{\"owner\":\"node-agent-e2e\",\"token\":1}' FROM n;" \
  >>"$WORK/seed.log" 2>&1 || die "journal flood failed"
EVENTS=$(sqlite3 "$DB" 'select count(*) from events;')
[ "$EVENTS" -ge 100000 ] || die "journal holds $EVENTS events, want at least 100000"

seed_run() {
  local run=$1 ticket=$2 token=$3
  $SEED --run "$run" --kind run_claimed \
    --payload "{\"owner\":\"node-agent-e2e\",\"token\":$token,\"ticket\":\"$ticket\",\"workflow\":\"orchestrate\",\"model\":\"e2e-offline\"}" \
    >>"$WORK/seed.log" 2>&1 || die "claim failed for $run"
  $SEED --run "$run" --kind run_started --payload '{"stall_limit_s":3600}' \
    >>"$WORK/seed.log" 2>&1 || die "start failed for $run"
}
seed_run E2E-RUNNING CDT-960-RUN 2
seed_run E2E-HALT CDT-960-HALT 3
mkdir -p "$MROOT/.claude/autopilot" || die "halt ledger directory failed"
printf '%s\n' '{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-30T00:00:00Z","run_id":"E2E-HALT","workflow":"orchestrate","ticket_id":"CDT-960-HALT","gate":"plan-approve","decision":"halt","decided_by":"auto","blocking_condition":"BC1","rationale":"CDT-960 operator decision","actor":"auto"}' \
  > "$MROOT/.claude/autopilot/CDT-960-HALT.jsonl" || die "halt card failed"
HALT_SEQ=$("$WORK/journalctl" append --db "$DB" --run-id E2E-HALT --kind run_halted \
  --payload '{"reason":"workflow_halt","detail":"the last autopilot card of ticket CDT-960-HALT is a halt: bc=BC1 (terminal autopilot card) gate=plan-approve rationale=CDT-960 operator decision","retry_budget":0,"retry_remaining":0}' \
  --card-path .claude/autopilot/CDT-960-HALT.jsonl --card-ts 2026-12-30T00:00:00Z --card-run-id E2E-HALT \
  2>>"$WORK/seed.log" | awk 'NR==1 {print $2}')
[ -n "$HALT_SEQ" ] || { cat "$WORK/seed.log" >&2; die "halt fixture failed"; }
seed_run E2E-SUSPENDED CDT-960-SUSPENDED 4
$SEED --run E2E-SUSPENDED --kind run_suspended --payload \
  '{"forced":false,"detail":"CDT-960 suspended fixture"}' \
  >>"$WORK/seed.log" 2>&1 || die "suspend fixture failed"
seed_run E2E-STOPPED CDT-960-STOP 5
$SEED --run E2E-STOPPED --kind run_halted --payload \
  '{"reason":"operator_halt","detail":"CDT-960 stopped fixture","retry_budget":0,"retry_remaining":0}' \
  >>"$WORK/seed.log" 2>&1 || die "stop fixture failed"
seed_run E2E-SHIP CDT-960-SHIP 6
$SEED --run E2E-SHIP --kind run_halted --payload \
  '{"reason":"operator_halt","detail":"CDT-960 shipped fixture","retry_budget":0,"retry_remaining":0}' \
  >>"$WORK/seed.log" 2>&1 || die "ship fixture failed"

# The output run uses the host's real Grok transcript layout below a temporary
# HOME and cwd. No operator transcript or model server is read.
$SEED --run E2E-RUNNING --start grok >>"$WORK/seed.log" 2>&1 || die "output start pair failed"
$SEED --run E2E-RUNNING --session E2E-SESSION >>"$WORK/seed.log" 2>&1 || die "output session pair failed"
ENCODED_CWD=${MROOT//\//%2F}
TRANSCRIPT_DIR="$HOME_DIR/.grok/sessions/$ENCODED_CWD/E2E-SESSION"
mkdir -p "$TRANSCRIPT_DIR" || die "transcript directory failed"
: > "$TRANSCRIPT_DIR/chat_history.jsonl"
N=1
while [ "$N" -le 320 ]; do
  printf '{"type":"assistant","content":"CDT-960 output line %03d"}\n' "$N" \
    >> "$TRANSCRIPT_DIR/chat_history.jsonl" || die "transcript write failed"
  N=$((N + 1))
done

# A temporary record root supplies the ship card and both master refs. The
# fake gh makes the first release-watch pass stop at its CI read, before any
# plugin update or deploy command can touch the operator's installation.
mkdir -p "$MROOT/.claude/autopilot" "$MROOT/repo" || die "record root failed"
printf '%s\n' '{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-30T00:00:00Z","run_id":"E2E-SHIP","workflow":"orchestrate","ticket_id":"CDT-960-SHIP","gate":"ship-choice","decision":"merge","decided_by":"auto","blocking_condition":null,"rationale":"CDT-960 e2e ship fixture","actor":"auto"}' \
  > "$MROOT/.claude/autopilot/CDT-960-SHIP.jsonl" || die "ship card failed"
if ! (cd "$MROOT" && git init -q -b master \
  && printf 'CDT-960 e2e fixture\n' > README.md \
  && git add README.md \
  && git -c user.name=e2e -c user.email=e2e@invalid commit -q -m 'release v9.9.9 CDT-960-SHIP' \
  && git tag v9.9.9 \
  && git update-ref refs/remotes/origin/master HEAD); then
  die "temporary release repository failed"
fi
# The temporary checkout is the only plugin root chiefd may resolve. The
# canary model endpoint and logging proxy make any unexpected network read
# visible; fake host commands make any unexpected spawn visible.
mkdir -p "$MROOT/.claude-plugin" "$HOME_DIR/.grok" || die "isolation directories failed"
printf '{"name":"dev-team"}\n' > "$MROOT/.claude-plugin/plugin.json" || die "temporary plugin manifest failed"
REAL_GIT=$(command -v git) || die "real git path unavailable"
for CMD in docker systemctl systemd-run claude grok codex cursor code curl wget; do
  cat > "$WORK/bin/$CMD" <<EOF || die "fake $CMD failed"
#!/bin/sh
printf '%s\n' "host-deny $CMD \$*" >> "\$CHIEF_E2E_HOST_LOG"
exit 1
EOF
  chmod +x "$WORK/bin/$CMD" || die "fake $CMD chmod failed"
done
cat > "$WORK/bin/bash" <<'EOF' || die "fake bash failed"
#!/bin/sh
printf 'bash-fake %s\n' "$*" >> "$CHIEF_E2E_HOST_LOG"
exit 1
EOF
chmod +x "$WORK/bin/bash" || die "fake bash chmod failed"
cat > "$WORK/bin/gh" <<'EOF' || die "fake gh failed"
#!/bin/sh
printf 'gh-fake %s\n' "$*" >> "$CHIEF_E2E_HOST_LOG"
exit 1
EOF
chmod +x "$WORK/bin/gh" || die "fake gh chmod failed"
cat > "$WORK/bin/git" <<'EOF' || die "git isolation wrapper failed"
#!/bin/sh
case " $* " in
  *"$DEVTEAM_MROOT"*)
    printf 'git-allow %s\n' "$*" >> "$CHIEF_E2E_HOST_LOG"
    exec "$CHIEF_E2E_REAL_GIT" "$@"
    ;;
esac
case "$PWD" in
  "$DEVTEAM_MROOT"*)
    printf 'git-allow %s\n' "$*" >> "$CHIEF_E2E_HOST_LOG"
    exec "$CHIEF_E2E_REAL_GIT" "$@"
    ;;
esac
printf 'host-deny git %s\n' "$*" >> "$CHIEF_E2E_HOST_LOG"
exit 1
EOF
chmod +x "$WORK/bin/git" || die "git isolation wrapper chmod failed"
cat > "$WORK/guard.mjs" <<'EOF' || die "network guard failed"
import http from "node:http";
import fs from "node:fs";
const [portText, proxyPortText, logPath, readyPath] = process.argv.slice(2);
const record = (kind, req) => fs.appendFileSync(logPath, `${kind} ${req.method} ${req.url}\n`);
const model = http.createServer((req, res) => {
  record("model", req);
  res.writeHead(200, {"content-type": "application/json"});
  res.end("{}");
});
const proxy = http.createServer((req, res) => {
  record("proxy", req);
  res.writeHead(502);
  res.end();
});
model.listen(Number(portText), "127.0.0.1", () => {
  proxy.listen(Number(proxyPortText), "127.0.0.1", () => fs.writeFileSync(readyPath, "ready\n"));
});
EOF
GUARD_PORT=$(chiefd_free_port 27000 27899) || die "no model guard port"
PROXY_PORT=$(chiefd_free_port 28000 28899) || die "no proxy guard port"
printf '[model."sonnet"]\nbase_url = "http://127.0.0.1:%s/v1"\n' "$GUARD_PORT" \
  > "$HOME_DIR/.grok/config.toml" || die "temporary model config failed"
setsid node "$WORK/guard.mjs" "$GUARD_PORT" "$PROXY_PORT" "$GUARD_LOG" "$GUARD_READY" \
  >"$WORK/guard.out" 2>&1 &
GUARD_PID=$!
READY=0
DEADLINE=$((SECONDS + 10))
while [ "$SECONDS" -lt "$DEADLINE" ]; do
  if [ -f "$GUARD_READY" ]; then
    READY=1
    break
  fi
  /bin/kill -0 "$GUARD_PID" 2>/dev/null || break
  sleep 0.1
done
if [ "$READY" != "1" ]; then
  cat "$WORK/guard.out" >&2
  die "isolation guard did not become ready"
fi
PORT=$(chiefd_free_port 25000 25899) || die "no chiefd port"
ORIGIN="http://127.0.0.1:$PORT"
CHIEFD_SPAWN_DIR=$MROOT
chiefd_spawn_served "$WORK" "$PORT" "$DB" "$WORK/chiefd.log" \
  "DEVTEAM_MROOT=$MROOT" "HOME=$HOME_DIR" "PATH=$WORK/bin:$PATH" \
  "DEVTEAM_RUNNER=off" "DEVTEAM_RUN_DB=$DB" "DEVTEAM_CP_MROOT=$MROOT" \
  "CP_VERSION_URL=$ORIGIN/v1/version" "CP_HTTP_URL=$ORIGIN/v1" \
  "HTTP_PROXY=http://127.0.0.1:$PROXY_PORT" "HTTPS_PROXY=http://127.0.0.1:$PROXY_PORT" \
  "ALL_PROXY=http://127.0.0.1:$PROXY_PORT" "NO_PROXY=127.0.0.1,localhost" \
  "http_proxy=http://127.0.0.1:$PROXY_PORT" "https_proxy=http://127.0.0.1:$PROXY_PORT" \
  "all_proxy=http://127.0.0.1:$PROXY_PORT" "no_proxy=127.0.0.1,localhost" \
  "GIT_CONFIG_NOSYSTEM=1" "CHIEF_E2E_HOST_LOG=$HOST_LOG" "CHIEF_E2E_REAL_GIT=$REAL_GIT"
READY=0
DEADLINE=$((SECONDS + 30))
while [ "$SECONDS" -lt "$DEADLINE" ]; do
  if curl -fsS -m 1 -o /dev/null "$ORIGIN/v1/version" 2>/dev/null; then
    READY=1
    break
  fi
  chiefd_target_alive "$CHIEFD_PID" "$CHIEFD_PGID" || break
  sleep 0.2
done
if [ "$READY" != "1" ]; then
  sed -n '1,40p' "$WORK/chiefd.log" >&2
  die "chiefd did not become ready"
fi
# The first watch pass is immediate; wait for its report, not for a later tick.
WATCH_READY=0
DEADLINE=$((SECONDS + 15))
while [ "$SECONDS" -lt "$DEADLINE" ]; do
  if curl -fsS -m 2 "$ORIGIN/v1/version" 2>/dev/null | jq -e '.release_watch.ts != null and .release_watch.ts != ""' >/dev/null 2>&1; then
    WATCH_READY=1
    break
  fi
  sleep 0.2
done
[ "$WATCH_READY" = "1" ] || die "release-watch report was not served"
DEBUG_PORT=$(chiefd_free_port 26000 26899) || die "no DevTools port"
setsid "$DOCKER_BIN" run --rm --name "$BROWSER_NAME" --network=host \
  --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp -e HOME=/tmp "$IMAGE" \
  chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
  --disable-background-networking --disable-component-update --no-first-run \
  --remote-debugging-port="$DEBUG_PORT" --remote-debugging-address=127.0.0.1 \
  --remote-allow-origins='*' --user-data-dir=/tmp/chief-e2e-profile \
  --window-size=1440,900 about:blank >"$IO/chromium.log" 2>&1 &
BROWSER_PID=$!
READY=0
DEADLINE=$((SECONDS + 20))
while [ "$SECONDS" -lt "$DEADLINE" ]; do
  if curl -fsS -m 1 -o /dev/null "http://127.0.0.1:$DEBUG_PORT/json/version" 2>/dev/null; then
    READY=1
    break
  fi
  sleep 0.2
done
if [ "$READY" != "1" ]; then
  sed -n '1,30p' "$IO/chromium.log" >&2
  die "Chromium DevTools did not become ready"
fi

CHIEF_E2E_SEED="$WORK/seed" CHIEF_E2E_DB="$DB" \
node "$HERE/test-chief-e2e.js" "$ORIGIN" "$DEBUG_PORT" "$ARTIFACT_DIR" \
  >"$IO/driver.out" 2>"$IO/driver.err"
DRIVER_RC=$?
cat "$IO/driver.out"
if [ "$DRIVER_RC" -ne 0 ] && [ "$DRIVER_RC" -ne 1 ]; then
  sed -n '1,40p' "$IO/driver.err" >&2
  die "browser driver failed"
fi
if [ -n "${CHIEF_E2E_DEBUG:-}" ]; then
  cat "$IO/driver.err" >&2
fi
[ -f "$ARTIFACT_DIR/results.json" ] || die "driver wrote no results"
TOTAL_COUNT=$(jq 'length' "$ARTIFACT_DIR/results.json")
[ "$TOTAL_COUNT" -gt 0 ] || die "driver ran no cases"
# Read the fixture API only after the browser's cold first-paint probes. An
# earlier curl would warm the board cache and hide the baseline Loading bug.
curl -fsS -m 10 "$ORIGIN/v1/runs" > "$IO/runs.json" || die "fixture runs read failed"
jq -e '.runs | length >= 6' "$IO/runs.json" >/dev/null 2>&1 || die "fixture runs missing from API"
jq -e '.runs[] | select(.run_id == "E2E-HALT" and .needs_operator == true)' "$IO/runs.json" >/dev/null 2>&1 \
  || die "halted fixture does not need the operator"
if ! jq -e '.runs[] | select(.run_id == "E2E-SHIP" and .shipped == true)' "$IO/runs.json" >/dev/null 2>&1; then
  cat "$IO/runs.json" >&2
  die "shipped fixture did not resolve"
fi
# AC1 isolation guard: the live process has only temporary roots and the
# runner is off. The canary/proxy logs and host wrappers prove that no model,
# operator, external-network, or real-host command was contacted.
if [ -s "$GUARD_LOG" ]; then
  cat "$GUARD_LOG" >&2
  die "temporary chiefd contacted the model canary or network proxy"
fi
if grep -q '^host-deny ' "$HOST_LOG"; then
  cat "$HOST_LOG" >&2
  die "temporary chiefd invoked a real host command"
fi
PROC_ENV=$(tr '\0' '\n' < "/proc/$CHIEFD_PID/environ") || die "cannot read temporary chiefd environment"
for EXPECTED in "DEVTEAM_MROOT=$MROOT" "HOME=$HOME_DIR" "DEVTEAM_RUNNER=off" \
  "CP_VERSION_URL=$ORIGIN/v1/version" "HTTP_PROXY=http://127.0.0.1:$PROXY_PORT"; do
  printf '%s\n' "$PROC_ENV" | grep -Fx "$EXPECTED" >/dev/null 2>&1 || \
    die "temporary chiefd environment lacks $EXPECTED"
done
PASS_COUNT=$(jq '[.[] | select(.status == "PASS")] | length' "$ARTIFACT_DIR/results.json")
FAIL_COUNT=$(jq '[.[] | select(.status == "FAIL")] | length' "$ARTIFACT_DIR/results.json")
KNOWN_COUNT=$(jq '[.[] | select(.status == "KNOWN-FAIL CDT-959")] | length' "$ARTIFACT_DIR/results.json")
printf 'chief-e2e: %s pass, %s fail, %s known-fail CDT-959; artifacts=%s\n' \
  "$PASS_COUNT" "$FAIL_COUNT" "$KNOWN_COUNT" "$ARTIFACT_DIR"
if [ "$FAIL_COUNT" -ne 0 ]; then
  exit 1
fi
# Registered known-fails are non-fatal when no ordinary case fails. The pass
# record still attests the exact command, HEAD, and clean invoking tree.
if [ "$ROOT" = "$SUITE_ROOT" ] || [ -n "${CHIEF_E2E_PASS_RECORD:-}" ]; then
  if [ -z "$(git -C "$SUITE_ROOT" status --porcelain 2>/dev/null)" ]; then
    GIT_DIR=$(git -C "$SUITE_ROOT" rev-parse --path-format=absolute --git-common-dir 2>/dev/null) || GIT_DIR=""
    RECORD=${CHIEF_E2E_PASS_RECORD:-$GIT_DIR/chief-e2e-pass.json}
    if [ -n "$GIT_DIR" ] && [ -n "$RECORD" ]; then
      COMMIT=$(git -C "$SUITE_ROOT" rev-parse HEAD) || COMMIT=""
      TMP_RECORD="$GIT_DIR/chief-e2e-pass.$$.tmp"
      if [ -n "$COMMIT" ]; then
        jq -n --arg commit "$COMMIT" --arg command \
          'bash control-plane/cmd/chiefd/web/test-chief-e2e.sh' --argjson cases "$PASS_COUNT" \
          --argjson known "$KNOWN_COUNT" \
          '{commit:$commit,tree_clean:true,command:$command,result:"PASS",cases:$cases,known_fail:$known}' \
          > "$TMP_RECORD" || { rm -f "$TMP_RECORD"; die "could not serialize pass record"; }
        mv "$TMP_RECORD" "$RECORD" || die "could not write pass record"
      fi
    fi
  fi
fi
SUCCEEDED=1
exit 0
