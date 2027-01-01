#!/usr/bin/env bash
# CDT-959 / SPEC-078 MUST AC1, AC2, AC3, AC5: a real chiefd serves a copy of
# the operator's journal to an isolated Chromium. The journal stream is paused
# during first paint, so the rows prove the snapshot path rather than a replay.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE=$(CDPATH= cd -- "$HERE/../../.." && pwd)
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
MROOT=$(cd "$(dirname "$(git -C "$HERE" rev-parse --git-common-dir 2>/dev/null)")" && pwd) || MROOT="$ROOT"
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
ROWFMT='%-4s %-58s %-32s %-32s %s\n'
PASS=0
FAILS=0
APP="$HERE/app.js"
# shellcheck source=./test-shots-lib.sh
. "$HERE/test-shots-lib.sh"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-live-recovery.XXXXXX") || exit 2
IO="$WORK/io"
mkdir -p "$IO" "$WORK/mroot" || exit 2
CHIEFD_PID=""
CHIEFD_PGID=""
BROWSER_PID=""
BROWSER_NAME="chief-live-recovery-$$"
chiefd_install_trap

die() { echo "chief-live-recovery: $*" >&2; exit 2; }
for TOOL in go jq curl sqlite3 node timeout; do
  command -v "$TOOL" >/dev/null 2>&1 || die "missing $TOOL"
done
[ -n "$ROOT" ] || die "no git checkout"
[ -x "$DOCKER_BIN" ] || die "missing docker client $DOCKER_BIN"
"$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1 || die "missing $IMAGE"

if ! (cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd \
  && CGO_ENABLED=0 go build -o "$WORK/seed" ./cmd/chiefd/web/conformance/stream/live/seed) \
  >"$WORK/build.log" 2>&1; then
  sed -n '1,20p' "$WORK/build.log" >&2
  die "chiefd or seeder build failed"
fi

# Use the operator's real journal when it is available. The synthetic fallback
# keeps the lane runnable in a clean checkout; both shapes exceed 100 000 rows
# and carry the same deterministic recovery runs used by the browser proofs.
SRC=${CHIEF_LIVE_RECOVERY_DB:-$MROOT/.claude/runs/run.db}
SOURCE_KIND=synthetic
if [ -f "$SRC" ] && [ "$(sqlite3 "$SRC" 'select count(*) from events;' 2>/dev/null)" -ge 100000 ]; then
  sqlite3 -cmd '.timeout 5000' "$SRC" ".backup '$WORK/journal.db'" || die "could not copy $SRC"
  SOURCE_KIND=real
else
  SEED="$WORK/seed --db $WORK/journal.db"
  $SEED --run CDT-959LIVE --kind run_claimed \
    --payload '{"owner":"node-agent-1","token":1,"ticket":"CDT-959LIVE","workflow":"orchestrate","model":"sonnet"}' \
    >"$WORK/flood-seed.log" 2>&1 || die "synthetic claim failed"
  $SEED --run CDT-959LIVE --kind run_started --payload '{"stall_limit_s":3600}' \
    >>"$WORK/flood-seed.log" 2>&1 || die "synthetic start failed"
  sqlite3 "$WORK/journal.db" "WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x < 100000)
    INSERT INTO events(ts,run_id,kind,payload_json)
    SELECT strftime('%Y-%m-%dT%H:%M:%SZ','now'),'CDT-959LIVE','heartbeat','{\"owner\":\"node-agent-1\",\"token\":1}' FROM n;" \
    || die "synthetic flood failed"
fi
EVENTS=$(sqlite3 "$WORK/journal.db" 'select count(*) from events;')
if [ "$EVENTS" -lt 100000 ]; then
  die "journal holds $EVENTS events, want at least 100000"
fi
row AC2 "the served journal exceeds 100 000 events" ">=100000" "$EVENTS ($SOURCE_KIND copy)" PASS

# Deterministic rows make every page's real-data assertion independent of the
# operator's current run mix. They are appended only to the temporary copy.
SEED="$WORK/seed --db $WORK/journal.db"
$SEED --run CDT-959HALT --kind run_claimed \
  --payload '{"owner":"node-agent-1","token":1,"ticket":"CDT-959HALT","workflow":"orchestrate","model":"sonnet"}' \
  >"$WORK/recovery-seed.log" 2>&1 || die "recovery claim failed"
$SEED --run CDT-959HALT --kind run_started --payload '{"stall_limit_s":3600}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "recovery start failed"
$SEED --run CDT-959HALT --kind run_halted --payload \
  '{"reason":"stalled","detail":"CDT-959 live recovery browser witness","retry_budget":2,"retry_remaining":2}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "recovery halt failed"
$SEED --run CDT-959REASON --kind run_claimed \
  --payload '{"owner":"node-agent-1","token":4,"ticket":"CDT-959REASON","workflow":"orchestrate","model":"sonnet"}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "reason claim failed"
$SEED --run CDT-959REASON --kind run_started --payload '{"stall_limit_s":3600}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "reason start failed"
$SEED --run CDT-959REASON --kind run_halted --payload \
  '{"reason":"workflow_halt","detail":"the last autopilot card of ticket CDT-959REASON is a halt: bc=BC1 (terminal autopilot card) gate=plan-approve rationale=CDT-959 full rationale: the plan gate needs a driver decision before the light-tier recovery can resume; AC2 remains unproven at the final commit.","retry_budget":0,"retry_remaining":0}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "reason halt failed"
if [ "$SOURCE_KIND" = "real" ]; then
  $SEED --run CDT-959LIVE --kind run_claimed \
    --payload '{"owner":"node-agent-1","token":2,"ticket":"CDT-959LIVE","workflow":"orchestrate","model":"sonnet"}' \
    >>"$WORK/recovery-seed.log" 2>&1 || die "live claim failed"
  $SEED --run CDT-959LIVE --kind run_started --payload '{"stall_limit_s":3600}' \
    >>"$WORK/recovery-seed.log" 2>&1 || die "live start failed"
fi

# The tab lane uses a terminal run so its host transcript and decision ledger
# stay readable without the watch taking the run over. Other lanes keep their
# original halted witness unchanged.
$SEED --run CDT-959TABS --kind run_claimed \
  --payload '{"owner":"node-agent-1","token":3,"ticket":"CDT-959TABS","workflow":"orchestrate","model":"sonnet","premise":"CDT-959 live recovery premise"}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "tabs claim failed"
$SEED --run CDT-959TABS --kind run_started --payload '{"stall_limit_s":3600}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "tabs start failed"
$SEED --run CDT-959TABS --start omp >>"$WORK/recovery-seed.log" 2>&1 \
  || die "tabs host start failed"
$SEED --run CDT-959TABS --session cdt959-tabs >>"$WORK/recovery-seed.log" 2>&1 \
  || die "tabs host session failed"
$SEED --run CDT-959TABS --kind run_completed --payload '{}' \
  >>"$WORK/recovery-seed.log" 2>&1 || die "tabs completion failed"

OMP_SLUG=$(printf '%s' "$PWD" | tr '/' '-')
mkdir -p "$WORK/home/.omp/agent/sessions/$OMP_SLUG" \
  "$WORK/mroot/.claude/autopilot" || die "could not create detail fixtures"
printf '%s\n' 'CDT-959 output witness one' 'CDT-959 output witness two' \
  >"$WORK/home/.omp/agent/sessions/$OMP_SLUG/2026-12-30T00:00:00Z_cdt959-tabs.jsonl" \
  || die "could not write the output transcript"
printf '%s\n' '{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-30T00:00:00Z","run_id":"CDT-959TABS","workflow":"orchestrate","ticket_id":"CDT-959TABS","gate":"plan-approve","decision":"halt","decided_by":"operator","blocking_condition":null,"rationale":"CDT-959 decision witness","actor":"claude-opus-driver","correction_seq":null}' \
  >"$WORK/mroot/.claude/autopilot/CDT-959TABS.jsonl" || die "could not write the decision ledger"

PORT=$(chiefd_free_port 25000 25899) || die "no chiefd port"
chiefd_spawn_served "$WORK" "$PORT" "$WORK/journal.db" "$WORK/chiefd.log" \
  "HOME=$WORK/home" "DEVTEAM_MROOT=$WORK/mroot"
ORIGIN="http://127.0.0.1:$PORT"
chiefd_wait_ready "$PORT" /v1/version 20
if [ "$READY" != "1" ]; then
  sed -n '1,20p' "$WORK/chiefd.log" >&2
  die "chiefd did not become ready"
fi
row AC2 "the test chiefd serves this tree" "ready" "$ORIGIN" PASS

section "AC1/AC5 — served fonts and bytes"
for PATHNAME in /static/style.css /static/app.js /static/halt-question.js / /needs /runs /chat /today; do
  NAME=$(printf '%s' "$PATHNAME" | tr '/?' '__')
  curl -fsS -m 10 -o "$IO/$NAME" "$ORIGIN$PATHNAME" || die "GET $PATHNAME failed"
done
for FILE in "$IO"/_static_style.css "$IO"/_static_app.js "$IO"/_static_halt-question.js \
  "$IO"/_ "$IO"/_needs "$IO"/_runs "$IO"/_chat "$IO"/_today; do
  if grep -qE 'chief-ui-canvas/|docs/mockups/' "$FILE"; then
    row AC5 "served bytes exclude mockup-host paths: ${FILE##*/}" "no occurrence" "found" FAIL
  else
    row AC5 "served bytes exclude mockup-host paths: ${FILE##*/}" "no occurrence" "clean" PASS
  fi
done

CSS_URLS=$(grep -oE 'url\([^)]*\)' "$IO/_static_style.css" | tr -d "\"'" | sed -E 's/^url\(//; s/\)$//' | sort -u)
[ -n "$CSS_URLS" ] || die "the served stylesheet has no url() targets"
while IFS= read -r URL || [ -n "$URL" ]; do
  [ -n "$URL" ] || continue
  case "$URL" in
    /static/*) ;;
    *) row AC1 "stylesheet target stays under /static" "/static/" "$URL" FAIL; continue ;;
  esac
  CODE=$(curl -sS -m 10 -D "$IO/font.headers" -o "$IO/font.body" -w '%{http_code}' "$ORIGIN$URL")
  MAGIC=$(head -c 4 "$IO/font.body")
  if [ "$CODE" = "200" ] && [ "$MAGIC" = "wOF2" ] \
    && grep -qi '^Content-Type: font/woff2' "$IO/font.headers"; then
    row AC1 "font $URL serves woff2" "200 font/woff2 wOF2" "$CODE $MAGIC" PASS
  else
    row AC1 "font $URL serves woff2" "200 font/woff2 wOF2" "$CODE $MAGIC" FAIL
  fi
done <<< "$CSS_URLS"

for FILE in "$IO"/_ "$IO"/_needs "$IO"/_runs "$IO"/_chat "$IO"/_today; do
  TARGETS=$(node - "$FILE" <<'NODE'
const fs = require("fs");
const html = fs.readFileSync(process.argv[2], "utf8");
for (const tag of html.matchAll(/<([a-z][a-z0-9]*)\b[^>]*>/gi)) {
  const kind = tag[1].toLowerCase();
  for (const attr of tag[0].matchAll(/(?:href|src)\s*=\s*["']([^"']+)["']/gi)) {
    console.log(`${kind}\t${attr[1]}`);
  }
}
NODE
) || die "served-target guard could not parse ${FILE##*/}"
  while IFS=$'\t' read -r KIND TARGET || [ -n "$TARGET" ]; do
    [ -n "$TARGET" ] || continue
    if [ "$KIND" = "a" ]; then
      ROUTE=${TARGET%%\?*}
      ROUTE=${ROUTE%%#*}
      case "$ROUTE" in
        /|/needs|/runs|/chat|/today)
          TARGET_CHECK="page anchor $ROUTE stays on a page route"
          TARGET_EXPECTED="page route"
          TARGET_VERDICT=PASS
          ;;
        *)
          TARGET_CHECK="page anchor stays on a page route"
          TARGET_EXPECTED="/ /needs /runs /chat /today"
          TARGET_VERDICT=FAIL
          ;;
      esac
    else
      case "$TARGET" in
        /favicon.ico)
          TARGET_CHECK="favicon stays at the embedded root"
          TARGET_EXPECTED="/favicon.ico"
          TARGET_VERDICT=PASS
          ;;
        /static/*)
          TARGET_CHECK="asset ${TARGET##*/} stays under /static"
          TARGET_EXPECTED="/static/"
          TARGET_VERDICT=PASS
          ;;
        *)
          TARGET_CHECK="asset target stays under /static"
          TARGET_EXPECTED="/static/"
          TARGET_VERDICT=FAIL
          ;;
      esac
    fi
    row AC5 "$TARGET_CHECK" "$TARGET_EXPECTED" "$TARGET" "$TARGET_VERDICT"
  done <<< "$TARGETS"
done

# Measure the fresh chiefd's cold path. The browser driver polls the painted
# DOM and records elapsed time; no snapshot warm-up hides the first board fold.

section "AC2 — snapshot first paint with the stream paused"
DEBUG_PORT=$(chiefd_free_port 26000 26899) || die "no DevTools port"
browser_spawn "$BROWSER_NAME" "$DEBUG_PORT" /tmp/chief-live-recovery-profile "$IO/chromium.log"
browser_wait_ready "$DEBUG_PORT"
if [ "$READY" != "1" ]; then
  sed -n '1,20p' "$IO/chromium.log" >&2
  die "Chromium DevTools did not become ready"
fi

for SPEC in \
  'today|/today' 'runs-list|/runs?view=list' 'runs-board|/runs?view=board' \
  'runs-timeline|/runs?view=timeline' 'chat|/chat' 'needs|/needs'; do
  NAME=${SPEC%%|*}
  PATHNAME=${SPEC#*|}
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    "$PATHNAME" 1440 2000 page >"$IO/$NAME.json" 2>"$IO/$NAME.driver.log"; then
    row AC2 "$NAME browser driver" "a reading" "driver failed" FAIL
    sed -n '1,8p' "$IO/$NAME.driver.log" >&2
    continue
  fi
  ERRORS=$(jq '.scriptErrors | length' "$IO/$NAME.json")
  equals AC2 "$NAME has no uncaught boot script error" "0" "$ERRORS"
  FONT_404S=$(jq '[.resourceErrors[] | select(.status == 404 and (.url | contains("/fonts/")))] | length' "$IO/$NAME.json")
  equals AC2 "$NAME has no font 404 in the browser console" "0" "$FONT_404S"
  BOOT_RUNS=$(jq '.bootRunsRequests // 0' "$IO/$NAME.json")
  equals AC2 "$NAME boot performs one snapshot board read" "1" "$BOOT_RUNS"
  PAINT_MS=$(jq '.paintMs // 999999' "$IO/$NAME.json")
  PAINTED=$(jq '.painted // false' "$IO/$NAME.json")
  LOADING=$(jq '.initial.loadingCount' "$IO/$NAME.json")
  if [ "$NAME" = "today" ]; then
    RUNS=$(jq '.initial.digestRunIds | length' "$IO/$NAME.json")
  else
    RUNS=$(jq '.initial.runIds | length' "$IO/$NAME.json")
  fi
  MARKER=$(jq -r --arg name "$NAME" '
    if $name == "today" then
      (.initial.digestRunIds | length > 0) and
      (.initial.countValues | map(tonumber) | any(. > 0)) and
      (.initial.text | contains("CDT-959"))
    elif $name == "needs" then
      (.initial.expectedNeeds > 0) and (.initial.text | contains("CDT-959"))
    else
      (.initial.runIds | length > 0) and (.initial.text | contains("CDT-959"))
    end' "$IO/$NAME.json")
  if [ "$LOADING" = "0" ] && [ "$RUNS" -gt 0 ] && [ "$MARKER" = "true" ] \
    && [ "$PAINTED" = "true" ] && [ "$PAINT_MS" -le 2000 ]; then
    row AC2 "$NAME paints real journal rows within 2 s with the stream paused" \
      "rows, no Loading…, real marker, paintMs<=2000" "paintMs=$PAINT_MS" PASS
  else
    row AC2 "$NAME paints real journal rows within 2 s with the stream paused" \
      "rows, no Loading…, real marker, paintMs<=2000" \
      "paintMs=$PAINT_MS painted=$PAINTED loading=$LOADING runs=$RUNS marker=$MARKER" FAIL
  fi
  SNAP=$(jq -r '.snapshotSeq // empty' "$IO/$NAME.json")
  STREAMS=$(jq -r '.streamURLs[]' "$IO/$NAME.json")
  CURSOR_OK=1
  [ -n "$SNAP" ] && [ "$SNAP" -gt 0 ] || CURSOR_OK=0
  [ -n "$STREAMS" ] || CURSOR_OK=0
  while IFS= read -r URL || [ -n "$URL" ]; do
    [ -n "$URL" ] || continue
    case "$URL" in
      *"?after="*) ;;
      *) CURSOR_OK=0; continue ;;
    esac
    AFTER=${URL##*after=}
    AFTER=${AFTER%%&*}
    [ "$AFTER" = "$SNAP" ] || CURSOR_OK=0
  done <<< "$STREAMS"
  if [ "$CURSOR_OK" = "1" ]; then
    row AC2 "$NAME opens the stream at the snapshot seq" "$SNAP" "$SNAP" PASS
  else
    row AC2 "$NAME opens the stream at the snapshot seq" "after=$SNAP" "$STREAMS" FAIL
  fi
done

section "AC2 — bounded replay above the snapshot cursor"
SNAP=$(curl -fsS -m 10 "$ORIGIN/v1/runs" | jq -r '.seq // 0')
$SEED --run CDT-959REPLAY --kind run_claimed \
  --payload '{"owner":"node-agent-1","token":3,"ticket":"CDT-959REPLAY","workflow":"orchestrate","model":"sonnet"}' \
  >"$IO/replay-seed.log" 2>&1 || die "replay event seed failed"
curl -sS -N -m 5 "$ORIGIN/v1/stream?after=$SNAP" >"$IO/replay.sse" 2>"$IO/replay.curl.log" || true
REPLAY_COUNT=$(grep -c '^id: ' "$IO/replay.sse")
REPLAY_BAD=$(awk -v cursor="$SNAP" '/^id: / { if ($2 <= cursor) bad++ } END { print bad+0 }' "$IO/replay.sse")
if [ "$REPLAY_COUNT" -gt 0 ] && [ "$REPLAY_COUNT" -lt 1000 ] && [ "$REPLAY_BAD" = "0" ]; then
  row AC2 "the cursor bounds replay on the large journal" "1..999 rows above $SNAP" \
    "$REPLAY_COUNT rows, $REPLAY_BAD at/below cursor" PASS
else
  row AC2 "the cursor bounds replay on the large journal" "1..999 rows above $SNAP" \
    "$REPLAY_COUNT rows, $REPLAY_BAD at/below cursor" FAIL
fi

section "AC3 — Rail default, toggle-only collapse, and persistence"
for WIDTH in 1280 1440 1920; do
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    /needs "$WIDTH" 2000 sidebar >"$IO/sidebar-$WIDTH.json" 2>"$IO/sidebar-$WIDTH.driver.log"; then
    row AC3 "sidebar driver at $WIDTH" "a reading" "driver failed" FAIL
    sed -n '1,8p' "$IO/sidebar-$WIDTH.driver.log" >&2
    continue
  fi
  for STATE in initial collapsed collapsedReload expandedAgain expandedReload; do
    READING=$(jq -r --arg state "$STATE" '
      if $state == "initial" then .initial
      elif $state == "collapsed" then .collapsed
      elif $state == "collapsedReload" then .collapsedReload
      elif $state == "expandedAgain" then .expandedAgain
      else .expandedReload end' "$IO/sidebar-$WIDTH.json")
    WIDTH_GOT=$(printf '%s' "$READING" | jq -r '.rail.width // 0')
    ARIA=$(printf '%s' "$READING" | jq -r '.rail.ariaExpanded // "missing"')
    TOGGLE=$(printf '%s' "$READING" | jq -r '.rail.toggleVisible // false')
    case "$STATE" in
      initial|expandedAgain|expandedReload)
        EXPECTED_WIDTH=224; EXPECTED_ARIA=true; EXPECTED_STORED="${STATE/initial/}" ;;
      *) EXPECTED_WIDTH=60; EXPECTED_ARIA=false; EXPECTED_STORED=collapsed ;;
    esac
    if [ "$STATE" = "initial" ]; then EXPECTED_STORED=""; fi
    if [ "$STATE" = "expandedAgain" ] || [ "$STATE" = "expandedReload" ]; then
      EXPECTED_STORED=expanded
    fi
    STORED=$(printf '%s' "$READING" | jq -r '.rail.stored // ""')
    LABELS=$(printf '%s' "$READING" | jq -r '.rail.labelFontSizes | unique | join(",")')
    SECTION=$(printf '%s' "$READING" | jq -r '.rail.sectionDisplay // "missing"')
    FOOT=$(printf '%s' "$READING" | jq -r '.rail.footVisible // false')
    WORKSPACE=$(printf '%s' "$READING" | jq -r '.rail.workspaceVisible // false')
    if [ "$EXPECTED_WIDTH" = "224" ]; then
      GOOD=1
      [ "$LABELS" != "0px" ] || GOOD=0
      [ "$SECTION" != "none" ] || GOOD=0
      [ "$FOOT" = "true" ] || GOOD=0
      [ "$WORKSPACE" = "true" ] || GOOD=0
      printf '%s' "$READING" | jq -r '.rail.navText' | grep -q 'Needs you' || GOOD=0
      printf '%s' "$READING" | jq -r '.rail.sectionText' | grep -q 'Summary' || GOOD=0
    else
      GOOD=1
      [ "$LABELS" = "0px" ] || GOOD=0
      [ "$SECTION" = "none" ] || GOOD=0
    fi
    if [ "$WIDTH_GOT" = "$EXPECTED_WIDTH" ] && [ "$ARIA" = "$EXPECTED_ARIA" ] \
      && [ "$TOGGLE" = "true" ] && [ "$STORED" = "$EXPECTED_STORED" ] && [ "$GOOD" = "1" ]; then
      row AC3 "$WIDTH $STATE Rail geometry and persisted choice" \
        "${EXPECTED_WIDTH}px aria=$EXPECTED_ARIA stored=$EXPECTED_STORED" \
        "${WIDTH_GOT}px aria=$ARIA stored=$STORED" PASS
    else
      row AC3 "$WIDTH $STATE Rail geometry and persisted choice" \
        "${EXPECTED_WIDTH}px aria=$EXPECTED_ARIA stored=$EXPECTED_STORED" \
        "${WIDTH_GOT}px aria=$ARIA stored=$STORED labels=$LABELS section=$SECTION" FAIL
    fi
  done
done

section "AC6 — visible overlay and dialog dismissal"
for CASE in detail ticket needs; do
  PATHNAME=/runs?view=list
  [ "$CASE" = "needs" ] && PATHNAME=/needs
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    "$PATHNAME" 1440 2000 "$CASE" >"$IO/ac6-$CASE.json" 2>"$IO/ac6-$CASE.driver.log"; then
    row AC6 "$CASE dismissal driver" "a DOM reading" "driver failed" FAIL
    sed -n '1,8p' "$IO/ac6-$CASE.driver.log" >&2
    continue
  fi
  case "$CASE" in
    detail)
      CHECK='.opened.detail == true and .inside.detail == true and .outsideClosed == true and .escClosed == true and .outside.detail == false'
      ;;
    ticket)
      CHECK='.inside.ticket == true and .backdropClosed == true and .escClosed == true and .dialogFirst.ticket == false and .dialogFirst.detail == true and .overlaySecond.detail == false'
      ;;
    needs)
      CHECK='.opened.detail == true and .inside.detail == true and .outsideClosed == true and .escClosed == true and .outside.url == "/needs" and .escaped.url == "/needs" and .outside.halt == .before.halt and .escaped.halt == .before.halt'
      ;;
  esac
  if jq -e "$CHECK" "$IO/ac6-$CASE.json" >/dev/null 2>&1; then
    row AC6 "$CASE outside, Esc, inside, and return state" "dismissal and return contract" \
      "$(jq -c . "$IO/ac6-$CASE.json")" PASS
  else
    row AC6 "$CASE outside, Esc, inside, and return state" "dismissal and return contract" \
      "$(jq -c . "$IO/ac6-$CASE.json")" FAIL
  fi
done

section "AC7 — visible run-detail tabs switch both ways"
if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
  /runs?view=list 1440 2000 tabs >"$IO/ac7-tabs.json" 2>"$IO/ac7-tabs.driver.log"; then
  row AC7 "visible tab driver" "five tab readings" "driver failed" FAIL
  sed -n '1,8p' "$IO/ac7-tabs.driver.log" >&2
else
  if jq -e '.labels == ["Overview", "Output", "Stages", "Activity", "Decisions"]' \
    "$IO/ac7-tabs.json" >/dev/null 2>&1; then
    row AC7 "sentence-case run detail tab labels" \
      'Overview Output Stages Activity Decisions' "$(jq -c .labels "$IO/ac7-tabs.json")" PASS
  else
    row AC7 "sentence-case run detail tab labels" \
      'Overview Output Stages Activity Decisions' "$(jq -c .labels "$IO/ac7-tabs.json")" FAIL
  fi
  for TAB in output stages journal decisions overview; do
    if jq -e --arg tab "$TAB" '
      .baseOK and (.tabs[] | select(.tab == $tab) |
      .selected.selected == [$tab] and .contentOK and .urlSame and .historySame and
      .selected.logVisible and .selected.rows[$tab] > 0 and
      (.returned == null or (.returned.selected == ["overview"] and .returnedOK and
        .returned.logVisible and .returned.rows.output > 0)) and
      ($tab != "decisions" or .selected.sourceDecisions > 0))
    ' "$IO/ac7-tabs.json" >/dev/null 2>&1; then
      row AC7 "visible $TAB tab and Overview return" "real rows, selected content, no URL/history write" \
        "$(jq -c --arg tab "$TAB" '.tabs[] | select(.tab == $tab)' "$IO/ac7-tabs.json")" PASS
    else
      row AC7 "visible $TAB tab and Overview return" "real rows, selected content, no URL/history write" \
        "$(jq -c --arg tab "$TAB" '.tabs[] | select(.tab == $tab)' "$IO/ac7-tabs.json")" FAIL
    fi
  done
fi

section "AC8 — measured full-height overlay and inner output scroll"
for WIDTH in 1280 1440 1920; do
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    /runs?view=list "$WIDTH" 2000 geometry >"$IO/ac8-$WIDTH.json" 2>"$IO/ac8-$WIDTH.driver.log"; then
    row AC8 "geometry driver at $WIDTH" "measured boxes" "driver failed" FAIL
    sed -n '1,8p' "$IO/ac8-$WIDTH.driver.log" >&2
    continue
  fi
  if jq -e '
    .before.overlay.x == 224 and .before.overlay.y == 0 and
    .before.overlay.right == .before.viewport.w and .before.overlay.bottom == .before.viewport.h and
    .before.log.overflowY == "auto" and .before.log.clientHeight > 0 and
    .before.log.scrollHeight > .before.log.clientHeight and .before.log.w > .before.overlay.w * 0.75 and
    .before.log.h <= .before.overlay.h and .after.scrollTop > 0 and
    .overviewBefore.log.overflowY == "auto" and .overviewBefore.log.clientHeight > 300 and
    .overviewBefore.log.scrollHeight > .overviewBefore.log.clientHeight and
    .overviewBefore.log.flexGrow == "1" and
    .overviewBefore.log.bottom > .overviewBefore.overlay.y + .overviewBefore.overlay.h * 0.5 and
    .overviewAfter.scrollTop > 0
  ' "$IO/ac8-$WIDTH.json" >/dev/null 2>&1; then
    row AC8 "$WIDTH overlay and output geometry" "sidebar edge to viewport right, full height, inner scroll" \
      "$(jq -c . "$IO/ac8-$WIDTH.json")" PASS
  else
    row AC8 "$WIDTH overlay and output geometry" "sidebar edge to viewport right, full height, inner scroll" \
      "$(jq -c . "$IO/ac8-$WIDTH.json")" FAIL
  fi
done

if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
  /runs?view=list 1440 2000 geometry-collapsed >"$IO/ac8-collapsed.json" 2>"$IO/ac8-collapsed.driver.log"; then
  row AC8 "collapsed Rail geometry driver" "measured boxes" "driver failed" FAIL
  sed -n '1,8p' "$IO/ac8-collapsed.driver.log" >&2
elif jq -e '
  .before.sidebar.w == 60 and .before.overlay.x == 60 and
  .before.overlay.y == 0 and .before.overlay.right == .before.viewport.w and
  .before.overlay.bottom == .before.viewport.h and .before.log.overflowY == "auto" and
  .before.log.clientHeight > 0 and .before.log.scrollHeight > .before.log.clientHeight and
  .after.scrollTop > 0
' "$IO/ac8-collapsed.json" >/dev/null 2>&1; then
  row AC8 "collapsed Rail overlay geometry" "60px rail edge to viewport right, full height" \
    "$(jq -c . "$IO/ac8-collapsed.json")" PASS
else
  row AC8 "collapsed Rail overlay geometry" "60px rail edge to viewport right, full height" \
    "$(jq -c . "$IO/ac8-collapsed.json")" FAIL
fi

section "AC9 — Board and Timeline mode preservation"
for MODE in board timeline; do
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    "/runs?view=$MODE" 1440 2000 "$MODE" >"$IO/ac9-$MODE.json" 2>"$IO/ac9-$MODE.driver.log"; then
    row AC9 "$MODE card click driver" "mode-preserving readings" "driver failed" FAIL
    sed -n '1,8p' "$IO/ac9-$MODE.driver.log" >&2
    continue
  fi
  if jq -e --arg mode "$MODE" '
    .opened.detail == true and .opened.mode == $mode and .opened.runsMode == $mode and
    (if $mode == "board" then .opened.boardPainted else .opened.timelinePainted end) and
    .closed != null and .closed.detail == false and .closed.mode == $mode and
    .closed.runsMode == $mode and
    (if $mode == "board" then .closed.boardPainted and .closed.boardScroll == .before.boardScroll
     else .closed.timelinePainted and .setup.left == 120 and
       .setup.scrollWidth > .setup.clientWidth and
       .before.timelineScrollLeft == 120 and
       .opened.timelineScrollLeft == .before.timelineScrollLeft and
       .closed.timelineScrollLeft == .before.timelineScrollLeft end)
  ' "$IO/ac9-$MODE.json" >/dev/null 2>&1; then
    row AC9 "$MODE card opens and closes without mode or reading-position change" \
      "same mode painted before, during, and after" "$(jq -c . "$IO/ac9-$MODE.json")" PASS
  else
    row AC9 "$MODE card opens and closes without mode or reading-position change" \
      "same mode painted before, during, and after" "$(jq -c . "$IO/ac9-$MODE.json")" FAIL
  fi
done

section "AC15 — one-line Today ids and the four-column Board"
for WIDTH in 1440 390; do
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    /today "$WIDTH" 2000 today-layout >"$IO/ac15-today-$WIDTH.json" 2>"$IO/ac15-today-$WIDTH.driver.log"; then
    row AC15 "Today id driver at $WIDTH" "one-line id readings" "driver failed" FAIL
    sed -n '1,8p' "$IO/ac15-today-$WIDTH.driver.log" >&2
  elif jq -e 'length > 0 and all(.[];
    .height <= (.lineHeight * 1.5 + 1) and
    (.whiteSpace == "nowrap" or .textOverflow == "ellipsis"))' \
    "$IO/ac15-today-$WIDTH.json" >/dev/null 2>&1; then
    row AC15 "Today ticket ids stay on one line at $WIDTH" \
      "nowrap or ellipsis, one line" "$(jq -c . "$IO/ac15-today-$WIDTH.json")" PASS
  else
    row AC15 "Today ticket ids stay on one line at $WIDTH" \
      "nowrap or ellipsis, one line" "$(jq -c . "$IO/ac15-today-$WIDTH.json")" FAIL
  fi
done

if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
  /runs?view=board 1440 2000 board-layout >"$IO/ac15-board.json" 2>"$IO/ac15-board.driver.log"; then
  row AC15 "Board layout driver" "column and action readings" "driver failed" FAIL
  sed -n '1,8p' "$IO/ac15-board.driver.log" >&2
elif jq -e '
  (.columns | length) == 4 and
  (([.columns[].w] | max) - ([.columns[].w] | min)) <= 1 and
  (.gaps | length) == 3 and
  (([.gaps[]] | max) - ([.gaps[]] | min)) <= 1 and
  all(.gaps[]; . >= 0 and . <= 20) and
  ([.cards[] | select(.group == "needs-you" and (.expectedVerbs | length > 0))] | length) > 0 and
  all(.cards[] | select(.group == "needs-you" and (.expectedVerbs | length > 0));
    .actions != null and .inlineLabels == [] and .labels == .phoneLabels and
    .actions.y >= .why.bottom)
' "$IO/ac15-board.json" >/dev/null 2>&1; then
  row AC15 "equal Board columns and separate shared action rows" \
    "four equal columns, equal gutters, actions below reasons" \
    "$(jq -c . "$IO/ac15-board.json")" PASS
else
  row AC15 "equal Board columns and separate shared action rows" \
    "four equal columns, equal gutters, actions below reasons" \
    "$(jq -c . "$IO/ac15-board.json")" FAIL
fi

section "AC16 — segmented header and run-detail chrome"
if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
  /runs?view=list 1440 2000 chrome >"$IO/ac16-chrome.json" 2>"$IO/ac16-chrome.driver.log"; then
  row AC16 "header and detail chrome driver" "DOM readings" "driver failed" FAIL
  sed -n '1,8p' "$IO/ac16-chrome.driver.log" >&2
elif jq -e '
  (.pages | length) == 6 and
  all(.pages[]; all(.links[]; (.decoration | test("underline") | not))) and
  all(.pages[] | select(.path == "/today" or (.path | startswith("/runs")));
    all(.links[]; .back | not)) and
  all(.pages[] | select(.path | startswith("/runs"));
    .groups == 1 and .modeLabels == ["List", "Board", "Timeline"]) and
  .detail.idCount == 1 and
  .detail.tabs == ["Overview", "Output", "Stages", "Activity", "Decisions"]
' "$IO/ac16-chrome.json" >/dev/null 2>&1; then
  row AC16 "one segmented mode control, clean headers, single id, sentence-case tabs" \
    "AC16 header and detail contract" "$(jq -c . "$IO/ac16-chrome.json")" PASS
else
  row AC16 "one segmented mode control, clean headers, single id, sentence-case tabs" \
    "AC16 header and detail contract" "$(jq -c . "$IO/ac16-chrome.json")" FAIL
fi

section "AC12 — short Today and Needs you reason lines"
for SPEC in 'today|/today' 'needs|/needs'; do
  NAME=${SPEC%%|*}
  PATHNAME=${SPEC#*|}
  for WIDTH in 1440 390; do
    if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
      "$PATHNAME" "$WIDTH" 2000 reasons >"$IO/ac12-$NAME-$WIDTH.json" 2>"$IO/ac12-$NAME-$WIDTH.driver.log"; then
      row AC12 "$NAME $WIDTH reason driver" "short reason and full detail readings" "driver failed" FAIL
      sed -n '1,8p' "$IO/ac12-$NAME-$WIDTH.driver.log" >&2
      continue
    fi
    if jq -e --arg width "$WIDTH" '
      (.page.rows | length > 0) and
      (all(.page.rows[];
        (.text | test("bc=|gate=|rationale=") | not) and
        (.text | contains("plan-approve")) and
        (.text | length <= 100) and
        (if $width == "390" then .height <= (.lineHeight * 1.5 + 1) else true end)
      )) and
      .detailReady and
      (.detail.text | contains("CDT-959 full rationale: the plan gate needs a driver decision before the light-tier recovery can resume; AC2 remains unproven at the final commit.")) and
      (.detail.premise | contains("CDT-959 full rationale: the plan gate needs a driver decision before the light-tier recovery can resume; AC2 remains unproven at the final commit.") | not) and
      (.detail.detailWhy | contains("CDT-959 full rationale: the plan gate needs a driver decision before the light-tier recovery can resume; AC2 remains unproven at the final commit."))
    ' "$IO/ac12-$NAME-$WIDTH.json" >/dev/null 2>&1; then
      row AC12 "$NAME $WIDTH short reason and full detail rationale" \
        "state + gate, bounded words, one phone line, no raw fields" \
        "$(jq -c '{rows:.page.rows,detailReady:.detailReady}' "$IO/ac12-$NAME-$WIDTH.json")" PASS
    else
      row AC12 "$NAME $WIDTH short reason and full detail rationale" \
        "state + gate, bounded words, one phone line, no raw fields" \
        "$(jq -c '{rows:.page.rows,detailReady:.detailReady,detailUrl:.page.url,detail:.detail}' "$IO/ac12-$NAME-$WIDTH.json")" FAIL
    fi
  done
done

section "Run facts — halt and blocking semantics"
for WIDTH in 1440 390; do
  if ! node "$HERE/test-chief-live-recovery.js" "$ORIGIN" "$DEBUG_PORT" \
    /needs "$WIDTH" 2000 facts >"$IO/run-facts-$WIDTH.json" 2>"$IO/run-facts-$WIDTH.driver.log"; then
    row AC4 "$WIDTH run-fact driver" "desktop pane and detail readings" "driver failed" FAIL
    sed -n '1,8p' "$IO/run-facts-$WIDTH.driver.log" >&2
    continue
  fi
  if jq -e --arg width "$WIDTH" '
    .detail.facts.Blocking == "BC1" and
    .detail.facts.Halt == "Waiting for plan-approve" and
    .detail.facts.State != .detail.facts.Halt and
    (.detail.text | contains("CDT-959 full rationale:")) and
    (if $width == "1440" then
      .pane.facts.Blocking == "BC1" and
      .pane.facts.Halt == "Waiting for plan-approve" and
      .pane.facts.State != .pane.facts.Halt
     else true end)
  ' "$IO/run-facts-$WIDTH.json" >/dev/null 2>&1; then
    row AC4 "$WIDTH run facts print blocking condition without rationale" \
      "desktop Needs you pane and desktop/phone detail" \
      "$(jq -c '{pane:.pane.facts,detail:.detail.facts}' "$IO/run-facts-$WIDTH.json")" PASS
  else
    row AC4 "$WIDTH run facts print blocking condition without rationale" \
      "desktop Needs you pane and desktop/phone detail" \
      "$(jq -c . "$IO/run-facts-$WIDTH.json")" FAIL
  fi
done

printf '\nchief-live-recovery: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-live-recovery: PASS — served fonts, snapshot first paint, bounded replay, Rail, bytes, dismissal, tabs, geometry, and modes"
