#!/usr/bin/env bash
# CDT-904 — the Chief live-data lane (SPEC-064 § "### CDT-904", AC2, AC2, AC3,
# AC7, AC15, AC16).
#
# The lane the CDT-904 audit demanded: every Chief screen rendered against a
# committed snapshot of LIVE chiefd responses, offline, in light and dark at
# 1440x900, 1280x820, and 390x844, before (the branch baseline) and after (this
# tree) — plus the DOM readings the recorded fixture's shapes cannot answer: the
# in-flight, served-empty, and failed first reads (AC2), the placeholder boxes
# that paint with no text (AC2), the five developer sentences (AC3), and the age
# ladder against a run whose last output landed 45 seconds ago (AC7).
#
#   bash control-plane/cmd/chiefd/web/test-chief-live-data.sh
#
# Env:
#   CHIEF_904_DOM=0        skip the DOM-reading block (AC2, AC3, AC6, AC7, AC8,
#                          AC9, AC10, AC11, AC12, AC13, AC14)
#   CHIEF_904_RENDERS=0    skip the render matrix (AC15)
#   CHIEF_904_BEFORE=0     skip the before-set (the pair rows then fail closed)
#   CHIEF_904_BASELINE     the baseline for the before-set and the scope check
#                          (default `git merge-base HEAD master`; an absent
#                          baseline fails the lane closed)
#   CHIEF_PAINTED_HEAD    the branch tip whose tree a release-state checkout
#                          stages; replaces HEAD for the painted diff
#   CHIEF_904_RENDERS_DIR  where the PNGs land
#                          (default ${TMPDIR:-/tmp}/CDT-904-renders — never the repo)
#   CHIEF_904_SCREENS      a space-separated shot filter (development only)
#   CHIEF_RENDER_USER      the container's --user (default $(id -u):$(id -g))
#   DOCKER_BIN             the sanctioned container client
#                          (default /home/devteam/bin/docker); DOCKER_HOST names
#                          the socket, as every Chief lane runs it
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools (no git root, no netpbm for the crop). A missing renderer is a FAIL row
# that names the pinned image, matching the lanes' fail-closed rule.
#
# The snapshot (conformance/live/snapshot.json) is a committed record of GETs
# against the operator's live chiefd; the reader (conformance/live/live-view.js)
# serves it to the staged page. The lane never contacts a chiefd and every
# container run is --network=none.
#
# The renderer is the sanctioned one and none is substituted: the pinned
# chief-conformance:cdt-714 container running chromium --headless --screenshot,
# per docs/internal/chief-ui-acceptance.md. The lane reads every PNG as bytes
# only — file, size, the IHDR chunk, md5sum — and never opens an image.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
LIVE="$CONF/live"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
INDEX="$WEB/index.html"
APP="$WEB/app.js"
CSS="$WEB/style.css"
SNAP="$LIVE/snapshot.json"
READER="$LIVE/live-view.js"
BOOTJS="$LIVE/live-boot.js"
DRIVER="$LIVE/live-check.js"
STUB="$CONF/stream/stub.js"
FPHONE="$CONF/frame-phone.html"
GO_WEB="$CHIEFD/web.go"
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"

DOM=${CHIEF_904_DOM:-1}
RENDERS=${CHIEF_904_RENDERS:-1}
BEFORE=${CHIEF_904_BEFORE:-1}
RENDER_DIR=${CHIEF_904_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-904-renders}
SCREEN_FILTER=${CHIEF_904_SCREENS:-}
# Development aids only: the DOM block reads one web tree (CHIEF_904_DOM_TREE,
# default the working tree) and CHIEF_904_DUMP=1 keeps each reading as JSON in
# the lane's I/O folder for a side-by-side diff. Neither opens a PNG.
DOM_TREE=${CHIEF_904_DOM_TREE:-$WEB}
DOM_DUMP=${CHIEF_904_DUMP:-0}
DOM_WIN=${CHIEF_904_DOM_WINDOW:-1440,1043}

ROWFMT='%-4s %-46s %-34s %-30s %s\n'
FAILS=0
PASS=0
die() { echo "chief-live-data: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$SNAP" "$READER" "$BOOTJS" "$DRIVER" \
  "$STUB" "$FPHONE" "$CROP" "$GO_WEB"; do
  [ -f "$F" ] || die "no shipped file: $F"
done

ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
[ -n "$ROOT" ] || die "no git checkout at $HERE"

# BASE is the branch baseline: the merge base with the default branch, named
# explicitly by CHIEF_904_BASELINE. AC15 and AC16 both read it and both fail
# closed without it — an after-set with no counterpart proves nothing.
BASE=${CHIEF_904_BASELINE:-$(git -C "$ROOT" merge-base HEAD master 2>/dev/null)}
if [ -n "$BASE" ] && ! git -C "$ROOT" rev-parse --verify "$BASE^{commit}" \
  >/dev/null 2>&1; then
  echo "chief-live-data: CHIEF_904_BASELINE names no commit: $BASE" >&2
  BASE=""
fi
# The commit's full hash is the baseline tree's folder name, so any name the
# operator passes (a branch, HEAD~1, a short hash) names one tree and no path
# separator reaches the folder.
if [ -n "$BASE" ]; then
  BASE=$(git -C "$ROOT" rev-parse "$BASE^{commit}") || BASE=""
fi

# --- AC15: the snapshot itself ----------------------------------------------
section "AC15 — the committed live snapshot"

if jq -e . "$SNAP" >/dev/null 2>&1; then
  row AC15 "the snapshot is one JSON document" "valid JSON" "valid" PASS
else
  row AC15 "the snapshot is one JSON document" "valid JSON" "jq refused it" FAIL
fi
if [ "$SNAP" -ef "$CONF/fixture.json" ]; then
  row AC15 "the snapshot is separate from the fixture" "conformance/live/" \
    "$SNAP" FAIL
else
  row AC15 "the snapshot is separate from the fixture" "conformance/live/" \
    "${SNAP#"$ROOT"/}" PASS
fi
SN_PROV=$(jq -c '.provenance' "$SNAP")
LATEST_RELEASE=$(jq -r '[.docs["/v1/runs"].runs[] | select(.release != null and .release.version != null)] | sort_by(.last_heartbeat_ts // "") | last | .release.version // empty' "$SNAP")
LATEST_RELEASE_KEY=$(jq -r '[.docs["/v1/runs"].runs[] | select(.release != null and .release.version != null)] | sort_by(.last_heartbeat_ts // "") | last | .run_id // empty' "$SNAP")
export LATEST_RELEASE LATEST_RELEASE_KEY
LIVE_RUN_ID=$(jq -r '[.docs["/v1/runs"].runs[] | select(.state == "running" and (.phase // "") != "" and .slot != "waiting")] | first | .run_id // empty' "$SNAP")
LIVE_PHASE=$(jq -r --arg id "$LIVE_RUN_ID" '.docs["/v1/runs"].runs[] | select(.run_id == $id) | .phase // empty' "$SNAP")
LIVE_STINT=$(jq -r --arg id "$LIVE_RUN_ID" '.docs["/v1/runs"].runs[] | select(.run_id == $id) | (.stint // .attempt // 1) | tostring' "$SNAP")
SLOT_HELD=$(jq '[.docs["/v1/queue"].slots[] | select(.state == "held")] | length' "$SNAP")
SLOT_CAP=$(jq -r '
  def slot_cap(events):
    [events[]? |
      select(.payload.effect == "slot.grant" and
        (.payload.intent.host_cap | type) == "number" and
        .payload.intent.host_cap > 0) |
      .payload.intent.host_cap] | first // 0;
  . as $root |
  ([
    $root.docs["/v1/queue"].slots[]?
    | select(.state == "held")
    | .run_id as $id
    | ($id | @uri) as $encoded
    | ($root.docs["/v1/runs/\($id)/events"]
       // $root.docs["/v1/runs/\($encoded)/events"]
       // {}) as $doc
    | slot_cap($doc.events)
  ] | map(select(. > 0)) | first // 0)
  | if . > 0 then .
    else [
      $root.docs[] | .events[]? |
      select(.payload.effect == "slot.grant" and
        (.payload.intent.host_cap | type) == "number" and
        .payload.intent.host_cap > 0) |
      .payload.intent.host_cap
    ] | first // 0
    end
' "$SNAP")
if [ "$SLOT_CAP" -gt 0 ]; then
  SLOT_USE_EXPECTED="$SLOT_HELD of $SLOT_CAP in use"
else
  SLOT_USE_EXPECTED="$SLOT_HELD in use"
fi
SUSPENDED_PHASE=$(jq -r '.docs["/v1/runs"].runs[] | select(.run_id == "CDT-861-r2" and .state == "suspended") | .phase // empty' "$SNAP")
export LIVE_RUN_ID LIVE_PHASE LIVE_STINT SUSPENDED_PHASE
for K in recorded clock chiefd_version commit hostname counts shapes normalized; do
  V=$(jq_r "$SN_PROV" ".$K")
  if [ -n "$V" ] && [ "$V" != "null" ]; then
    row AC15 "the provenance names the $K" "a recorded value" \
      "$(printf '%s' "$V" | head -c 26)" PASS
  else
    row AC15 "the provenance names the $K" "a recorded value" "absent" FAIL
  fi
done
printf 'snapshot recorded: %s\n' "$(jq_r "$SN_PROV" '.recorded')"
has AC15 "the MATCH step prints the snapshot recorded time" "$CONF/check-mockup-pixels.sh" 'Live snapshot recorded:'
N_RUNS=$(jq_r "$SN_PROV" '.counts.runs')
N_HALTS=$(jq_r "$SN_PROV" '.counts.halts')
N_RECS=$(jq_r "$SN_PROV" '.counts.runs_recorded')
if [ "${N_RUNS:-0}" -gt 0 ] && [ -n "$N_HALTS" ]; then
  row AC15 "the run and halt counts" "recorded counts" \
    "$N_RUNS runs ($N_RECS recorded), $N_HALTS halts" PASS
else
  row AC15 "the run and halt counts" "recorded counts" \
    "$N_RUNS runs, $N_HALTS halts" FAIL
fi
EVENT_DOCS=$(jq '[. as $root | $root.docs["/v1/runs"].runs[] as $r
  | select(($root.docs["/v1/runs/\($r.run_id)/events"].events // [] | length) > 0)] | length' "$SNAP" 2>/dev/null)
equals AC15 "every run row has a real events document" "$N_RUNS" "${EVENT_DOCS:-0}"
NORMALIZED_EVENT_MISMATCH=0
while IFS=$'\t' read -r FROM Variant; do
  [ -n "$FROM" ] || continue
  SAME=$(jq -r --arg from "/v1/runs/$FROM/events" --arg variant "/v1/runs/$Variant/events" \
    --arg id "$Variant" '.docs[$from].events as $source
      | .docs[$variant].events as $derived
      | ($source | map(.run_id = $id)) == $derived' "$SNAP" 2>/dev/null)
  [ "$SAME" = true ] || NORMALIZED_EVENT_MISMATCH=$((NORMALIZED_EVENT_MISMATCH + 1))
done < <(jq -r '.provenance.normalized[] | [.from, .run_id] | @tsv' "$SNAP")
equals AC15 "normalized runs derive events from their source run" "0" "$NORMALIZED_EVENT_MISMATCH"
BOUNDS_OK=$(jq -r '.provenance.counts.events_docs == .provenance.counts.runs
  and .provenance.bounds.events_head_rows > 0 and .provenance.bounds.events_rows > 0' "$SNAP" 2>/dev/null)
equals AC15 "provenance counts and bounds cover every events document" "true" "${BOUNDS_OK:-false}"
hasnt AC3 "the visible Today footer has no ticket or AC id" "$APP" \
  "Today is a digest: it names ships, decisions, and open halts — the runs list lives only on the Runs page (CDT-864 AC4)."
has AC3 "the visible Today footer uses operator words" "$APP" \
  "Today names ships, decisions, and open halts. The full runs list is on the Runs page."
hasnt AC3 "the visible Chat note has no ticket or AC id" "$APP" \
  "No runs list here — the rail's Runs page is the only list (CDT-864 AC4)."
has AC3 "the visible Chat note uses operator words" "$APP" \
  "Runs has the full list; this panel names only runs in the thread."
hasnt AC3 "Chat metadata uses operator words" "$APP" 'from /v1/runs'
hasnt AC3 "Chat metadata uses operator words" "$APP" 'from /v1/halts'
hasnt AC3 "Chat template has no AC status token" "$APP" 'AC2=UNVERIFIED'
hasnt AC3 "the Today working line has no Slot jargon" "$APP" ' in a Slot: '
has AC3 "the Today working line is compact" "$APP" ' working'
has AC3 "the Today working line links Open Timeline" "$APP" 'Open Timeline'
hasnt AC8 "the Today stat labels are short operator words" "$APP" 'runs on the plane'
has AC8 "the Today stat labels include open halts" "$APP" '>open halts</span>'
has AC8 "the Today stat labels include answered today" "$APP" '>answered today</span>'
has AC7 "Needs uses the Runs ghost Filter control" "$APP" \
  'data-actions=\"needs you\"><span class=\"b g\"><svg'
has AC6 "the dialog has a visible theme button" "$INDEX" 'class="b g rt-theme"'
has AC6 "the theme hook is inside the Run a ticket dialog" "$INDEX" 'id="rt-theme" type="button" class="b g rt-theme"'
has AC6 "the theme hook remains callable without a dialog button" "$APP" 'function rtToggleTheme()'

# The documents the rendered screens read. AC15 names four; the rest are every
# other GET the screens call. An absent document answers 404 on the live node as
# well (GET /v1/chat), and the reader answers the same way.
for P in /v1/runs "/v1/runs?digest=today" /v1/halts /v1/queue /v1/checks \
  /v1/tickets /v1/version /v1/model /v1/graph \
  /v1/runs/CDT-867 /v1/runs/CDT-867/events /v1/runs/CDT-867/output \
  /v1/runs/CDT-867/subagents /v1/runs/CDT-846 /v1/runs/CDT-846/events \
  /v1/runs/CDT-872 /v1/runs/CDT-872/events; do
  if jq -e --arg p "$P" '.docs | has($p)' "$SNAP" >/dev/null 2>&1; then
    row AC15 "the snapshot answers GET $P" "a served document" "recorded" PASS
  else
    row AC15 "the snapshot answers GET $P" "a served document" "absent" FAIL
  fi
done

# The shapes AC15 names, each read back out of the snapshot. The audit drew the
# defects on these rows and on no others.
ACTIVES=$(jq -r '[.docs["/v1/runs"].runs[] | select(.state=="running") | .run_id] | join(" ")' "$SNAP")
HALTEDS=$(jq -r '[.docs["/v1/runs"].runs[] | select((.state//"")|startswith("halted")) | .run_id] | length' "$SNAP")
PARKEDS=$(jq -r '[.docs["/v1/runs"].runs[] | select(.state=="suspended") | .run_id] | join(" ")' "$SNAP")
NEEDYS=$(jq -r '[.docs["/v1/runs"].runs[] | select(.needs_operator==true) | .run_id] | join(" ")' "$SNAP")
LONGTITLE=$(jq -r '[.docs["/v1/runs"].runs[]
  | select(((.title // "") | length) > 80 and .state == "completed")
  | "\(.run_id):\(.title | length)chars"] | join(" ")' "$SNAP")
[ -n "$ACTIVES" ] \
  && row AC15 "an active run" "at least one" "$ACTIVES" PASS \
  || row AC15 "an active run" "at least one" "none" FAIL
[ "${HALTEDS:-0}" -gt 0 ] \
  && row AC15 "a halted run" "at least one" "$HALTEDS halted" PASS \
  || row AC15 "a halted run" "at least one" "none" FAIL
[ -n "$PARKEDS" ] \
  && row AC15 "a suspended (parked) run" "at least one" "$PARKEDS" PASS \
  || row AC15 "a suspended (parked) run" "at least one" "none" FAIL
[ -n "$NEEDYS" ] \
  && row AC15 "an open halt the operator owes an answer to" "needs_operator" \
      "$NEEDYS" PASS \
  || row AC15 "an open halt the operator owes an answer to" "needs_operator" \
      "none" FAIL
LONGN=$(printf '%s' "$LONGTITLE" | sed -n 's/.*:\([0-9]*\)chars.*/\1/p')
[ "${LONGN:-0}" -gt 80 ] \
  && row AC15 "a completed run over 80 chars of title" "over 80" \
      "$LONGTITLE chars" PASS \
  || row AC15 "a completed run over 80 chars of title" "over 80" \
      "${LONGTITLE:-none}" FAIL
SUBRUN=$(jq_r "$SN_PROV" '.shapes.sub_minute_age')
SUBAGE=$(jq -r --arg r "$SUBRUN" '
  (.provenance.clock | fromdate) as $clock
  | (.docs["/v1/runs"].runs[]? | select(.run_id == $r) | .last_heartbeat_ts
     | fromdate) as $ts
  | ($clock - $ts) | floor' "$SNAP" 2>/dev/null)
if [ -n "$SUBRUN" ] && [ "${SUBAGE:-0}" -ge 1 ] && [ "${SUBAGE:-0}" -lt 60 ]; then
  row AC15 "a run with a sub-minute last-output age" "under 60 s" \
    "$SUBRUN at ${SUBAGE}s" PASS
else
  row AC15 "a run with a sub-minute last-output age" "under 60 s" \
    "${SUBRUN:-none} at ${SUBAGE:-no} s" FAIL
fi
if jq -e '.provenance.normalized | length > 0' "$SNAP" >/dev/null 2>&1; then
  row AC15 "every normalized row is named in provenance" "a marked shape" \
    "$(jq -r '[.provenance.normalized[].run_id] | join(" ")' "$SNAP")" PASS
else
  row AC15 "every normalized row is named in provenance" "a marked shape" \
    "none named" FAIL
fi
if grep -q -- '--network=none' "$0"; then
  row AC15 "the lane reads the snapshot offline" "--network=none" \
    "every container run carries it" PASS
else
  row AC15 "the lane reads the snapshot offline" "--network=none" "absent" FAIL
fi
if [ -n "$BASE" ]; then
  row AC15 "the before-set's baseline" "a merge base with master" \
    "$(git -C "$ROOT" rev-parse --short "$BASE")" PASS
else
  row AC15 "the before-set's baseline" "a merge base with master" \
    "none (CHIEF_904_BASELINE unset and the merge base is empty)" FAIL
fi

# --- DRIVER-RULING-904-REVIEW-6: the source contracts behind the painted fixes
section "AC4 — review-6 source contracts"
hasnt AC4 "Y1 timeline has no synthetic phase ladder" "$APP" "MOCKUP_PHASE_LADDER"
hasnt AC4 "Y1 timeline has no synthetic phase reader" "$APP" "timelineMockupPhases"
has AC4 "Y2 Today rows use the shared reason reader" "$APP" "function runRowReason"
has AC4 "Y3 visible state labels have one canonical reader" "$APP" "function canonicalStateWord"
has AC4 "Y4 board cards use the shared status reader" "$APP" "function boardCardStatus"
has AC4 "Y5 phone cards use the shared action reader" "$APP" "function cardActionVerbs"
has AC4 "Y6 heartbeat uses clock words" "$APP" "function heartbeatClock"
has AC6 "U4 status subtitle agrees with the running count" "$APP" 'openHalt || count === 1 ? "current run" : "current runs"'
hasnt AC6 "U4 chat has no scripted seed fallback" "$APP" "chatSeedMessages"
has AC4 "U5 phase names are lowercased at the shared reader" "$APP" 'r.phase.trim().toLowerCase()'
has AC4 "U1 the Runs header counts ticketRows" "$APP" '`All · ${ticketRows(source).length} runs`' 
has AC4 "Y6 resume availability follows the action gate" "$APP" 'allowedActionsFor(r).some((a) => a.verb === "resume") ? RESUME_AVAILABLE : RESUME_NOT_AVAILABLE'
hasnt AC4 "Y6 a stopped run does not use the raw capability flag" "$APP" 'r.resume_supported === true ? "Resume: Available" : "Resume: Not available"'
has AC4 "Y6 run facts print the served blocking condition" "$APP" 'out.push(["Blocking", factLine([r.halt.blocking_condition,'
has AC4 "Y6 non-card halt uses plain reason words" "$APP" 'card ? `Waiting for ${card.gate}` : haltReasonWords(r.halt.reason)'
OUTCOME_PAINT_WIDTH=$(awk '/body\[data-cdt904-live="true"\].*timeline-outcome/ {
  if ($0 ~ /(^|[;{])width:max-content([;}]|$)/) found=1
} END { print found ? "present" : "absent" }' "$CSS")
equals AC4 "Y1 live timeline outcome labels have an explicit max-content width" \
  "present" "$OUTCOME_PAINT_WIDTH"
AXIS_LAYER_PROMOTION=$(awk '/body\[data-cdt904-live="true"\].*\.axis\{/ {
  if ($0 ~ /(^|[;{])will-change:transform([;}]|$)/ ||
      $0 ~ /(^|[;{])transform:translateZ\(0\)([;}]|$)/) found=1
} END { print found ? "present" : "absent" }' "$CSS")
equals AC4 "Y1 live Timeline scroll axis is layer-promoted" \
  "present" "$AXIS_LAYER_PROMOTION"

# --- The staging ------------------------------------------------------------
# One staged page: the tree's own shipped files, the snapshot inlined into the
# boot, the stream lane's stub for the timers and the streams, the snapshot
# reader over the stub's fetch, and the shot driver. conformance/stage.sh owns
# the fixture staging; this lane owns its own tree because the fixture is not
# what it renders (SPEC-064 AC15: "stored separately from conformance/fixture.json").
#
# `stage_live` is the shared library's (test-shots-lib.sh), together with
# `shot_window`, `live_shot`, and `render_one` — the shapes the shell lane shares
# (Copy-extract, SPEC-003; the CDT-904 plan's "Copy-extract" section). The hooks
# below pick this lane's shape: the live stager, one staged tree per screen, the
# byte floor on the frame's own pixel budget, and a frame name in the PNG.
SHOT_AC=AC15
SHOT_STAGER=stage_live
SHOT_CACHED=1
SHOT_MIN_BYTES=scaled

# driver_into <staged-index> — slot the DOM reader in behind app.js.
driver_into() {
  sed 's#</body>#<script src="live-check.js"></script></body>#' \
    "$1" > "$1.new" && mv "$1.new" "$1"
}

# unescape_pre — the DOM dump's text-node escapes, undone.
unescape_pre() {
  sed -e 's/&lt;/</g' -e 's/&gt;/>/g' -e 's/&#39;/'"'"'/g' -e 's/&quot;/"/g' \
      -e 's/&amp;/\&/g'
}

# --- AC2/AC3/AC7/AC8/AC11: the painted page under each state -----------------
section "AC2/AC3/AC7/AC8/AC11 — the painted page, from live data"

if [ "$DOM" != "1" ]; then
  row AC2 "the painted page" "the built DOM" "skipped (CHIEF_904_DOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC2 "the sanctioned renderer" "$DOCKER_BIN" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC2 "the sanctioned renderer" "$IMAGE runs chromium" \
    "the pinned image is absent" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-live-data"
  if ! mkdir -p "$IO"; then
    row AC2 "the lane stages" "$IO is writable" "cannot create $IO" FAIL
  else
    # read_dom <scenario> <screen> <delay> <budget> [query] [theme] [window]
    #          [page] — stage, dump, and hand the reading document back in $DOC.
    # A page that leaves no reading, faults in the harness channel, or answers no
    # JSON is its own FAIL row. The window defaults to the lane's desktop frame;
    # AC8's wrap law reads the same page at 1440, 1280, and 390 (the frames AC15
    # names, each paid chromium's 143 px of dump-dom chrome). chromium clamps
    # --window-size at 500 px, so the 390 read rides the conformance phone frame
    # (the same 500,990 + 390 px iframe the shot lanes and the chat lane ride).
    read_dom() {
      local scn=$1 scr=$2 delay=$3 budget=$4 qs=${5:-} theme=${6:-light}
      local win=${7:-$DOM_WIN} page=${8:-index.html}
      local tag sd US FAULT qtag
      qtag=$(printf '%s' "$qs" | sed 's/[^A-Za-z0-9._-]/_/g')
      tag="${scn}-${scr}-${theme}-${win//,/x}-${page%.html}${qtag:+-$qtag}"
      sd="$IO/dom-$tag"
      US="${CHIEF_RENDER_USER:-$(id -u):$(id -g)}"
      DOC=""
      if [ "$scn" = fixture ]; then
        if ! stage_fixture "$DOM_TREE" "$scr" "$scn" "$sd" || ! cp "$DRIVER" "$sd/live-check.js"; then
          row AC2 "stage $scr ($scn)" "the page stages" "the staged tree failed" FAIL
          return 1
        fi
      elif ! stage_live "$DOM_TREE" "$scr" "$scn" "$sd" "$delay"; then
        row AC2 "stage $scr ($scn)" "the page stages" "the staged tree failed" FAIL
        return 1
      fi
      if ! driver_into "$sd/index.html"; then
        row AC2 "stage $scr ($scn)" "the reader slots in" "the page copy failed" FAIL
        return 1
      fi
      "$DOCKER_BIN" run --rm --network=none --user "$US" --read-only --tmpfs /tmp \
        -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
        chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
        --allow-file-access-from-files --user-data-dir=/tmp/p \
        --window-size="$win" --virtual-time-budget="$budget" \
        --dump-dom "file:///work/$page?theme=$theme$qs" \
        >"$IO/$tag.dump" 2>"$IO/$tag.dump.stderr"
      if [ ! -s "$IO/$tag.dump" ]; then
        sed -n '1,6p' "$IO/$tag.dump.stderr" >&2
        row AC2 "chromium paints $scr ($scn)" "a DOM dump" "the dump was empty" FAIL
        return 1
      fi
      FAULT=$(pre_text "$IO/$tag.dump" live-fault)
      if [ -n "$FAULT" ]; then
        row AC2 "$scr ($scn) paints with no harness fault" "no fault" \
          "$(printf '%s' "$FAULT" | head -c 60)" FAIL
      fi
      DOC=$(pre_text "$IO/$tag.dump" live-rows | unescape_pre)
      if [ -z "$DOC" ]; then
        row AC2 "$scr ($scn) reports its readings" "the driver reports" \
          "no reading in the dump" FAIL
        return 1
      fi
      if ! printf '%s' "$DOC" | jq -e . >/dev/null 2>&1; then
        row AC2 "$scr ($scn) reports its readings" "one JSON document" \
          "the reading is not JSON" FAIL
        DOC=""
        return 1
      fi
      dq() { printf '%s' "$DOC" | command jq -r "$1" 2>/dev/null; }
      if [ "$DOM_DUMP" = "1" ]; then
        printf '%s' "$DOC" | command jq . >"$IO/dom-$tag.json" 2>/dev/null
      fi
      return 0
    }
    row_served_version() { # ac check
      local vtxt plugin_version
      vtxt=$(dq '[.rail[] | select(.sel == "#brand-version") | .text] | first')
      plugin_version=$(jq -r '.docs["/v1/version"].plugin_version // ""' "$SNAP")
      if [ -n "$plugin_version" ] && [ "$vtxt" = "v$plugin_version" ]; then
        row "$1" "$2" "v$plugin_version" "$vtxt" PASS
      else
        row "$1" "$2" "v$plugin_version" "${vtxt:-no version text}" FAIL
      fi
    }
    # want <ac> <check> <jq> <expected> — one reading, one verdict.
    want() { # ac check program expected
      local got
      got=$(dq "$3")
      if [ "$got" = "$4" ]; then
        row "$1" "$2" "$4" "${got:0:40}" PASS
      else
        row "$1" "$2" "$4" "${got:0:60}" FAIL
      fi
    }
    says() { # ac check program needle — the reading contains the needle
      local got
      got=$(dq "$3")
      case "$got" in
        *"$4"*) row "$1" "$2" "names: $4" "found" PASS ;;
        *) row "$1" "$2" "names: $4" "${got:0:60}" FAIL ;;
      esac
    }
    saysnt() { # ac check program needle — the reading's inverse
      local got
      got=$(dq "$3")
      case "$got" in
        *"$4"*) row "$1" "$2" "stays out: $4" "found" FAIL ;;
        *) row "$1" "$2" "stays out: $4" "absent" PASS ;;
      esac
    }

    # (1) The read in flight: a delayed board read, dumped inside the delay.
    if read_dom flight Runs 5000 500; then
      N=$(dq '.emptyBoxes | length')
      if [ "${N:-x}" = "0" ]; then
        row AC2 "the in-flight page paints no empty placeholder box" "none" \
          "none" PASS
      else
        row AC2 "the in-flight page paints no empty placeholder box" "none" \
          "$N: $(dq '[.emptyBoxes[] | .sel] | join(",")')" FAIL
      fi
      says AC2 "Runs in flight words the read" '.regions.boardNone' "Loading…"
      saysnt AC2 "Runs in flight paints no empty row" '.regions.boardNone' "Nothing has run yet"
    fi
    if read_dom flight Needs 5000 500; then
      says AC2 "Needs you in flight words the read" '.regions.inbox' "Loading…"
      saysnt AC2 "Needs you in flight paints no empty list" '.regions.inbox' "Nothing needs you"
      says AC2 "the decision pane in flight words the read" '.regions.decision' "Loading…"
      want AC2 "the ruling box is not painted in flight" '.pane.rulingShown' "false"
    fi
    if read_dom flight Today 5000 500; then
      saysnt AC2 "Today in flight paints no empty words" '.regions.todayWorking' "No run is working"
      says AC2 "Today in flight words the read" '.regions.todayWorking' "Loading…"
    fi
    # (1b) The run detail read is a first read too: live-view delays the
    # wildcard `/v1/runs/{id}`, so a dump inside the delay catches the overlay
    # mid-read (no served content painted), and the answered dump paints it.
    if read_dom flight Detail 5000 500 "&open=run-page&run=CDT-867"; then
      want AC2 "the overlay opens while its read is in flight" '.detail.open' "true"
      want AC2 "the in-flight overlay paints no facts" '.detail.facts' "0"
      want AC2 "the in-flight overlay paints no fields" '.detail.fields' "0"
      want AC2 "the in-flight overlay paints no events" '.detail.events' "0"
      want AC2 "the in-flight overlay paints no decision cards" '.detail.decisions' "0"
      says AC2 "the in-flight overlay words the premise read" '.regions.premise' "Reading runs…"
    fi
    if read_dom served Detail 0 4000 "&open=run-page&run=CDT-867"; then
      NF=$(dq '.detail.facts')
      if [ "${NF:-0}" -gt 0 ]; then
        row AC2 "the answered overlay paints its served facts" "over 0" \
          "$NF facts" PASS
      else
        row AC2 "the answered overlay paints its served facts" "over 0" \
          "${NF:-none}" FAIL
      fi
      NEV=$(dq '.detail.events')
      if [ "${NEV:-0}" -gt 0 ]; then
        row AC2 "the answered overlay paints its served events" "over 0" \
          "$NEV rows" PASS
      else
        row AC2 "the answered overlay paints its served events" "over 0" \
          "${NEV:-none}" FAIL
      fi
      saysnt AC2 "the answered overlay drops the in-flight line" \
        '.regions.premise' "Reading runs…"
      # CDT-904 recovery r3 (D3): this is the run the operator stopped, and its
      # halt names no retry budget. The overlay prints no budget count at all —
      # no "0 of 0", no "0/0", no "Retries" row — and its Retry stays offered.
      saysnt AC10 "the stopped run's overlay prints no zero-of-zero budget" \
        '.detail.factsText' "0 of 0"
      saysnt AC10 "the stopped run's overlay prints no zero-slash-zero budget" \
        '.detail.factsText' "0/0"
      saysnt AC10 "the stopped run's overlay prints no Retries row" \
        '.detail.factsText' "Retries"
      NRETRY=$(dq '[.verbs[] | select(.id == "action-retry" and .disabled == false
        and .hidden == false)] | length')
      equals AC10 "the stopped run's overlay offers an enabled Retry" "1" "${NRETRY:-0}"
      LIVEV=$(dq '[.verbs[] | select(.disabled == false and .hidden == false) | .id]
        | join(",")')
      equals AC10 "the stopped run's row is Retry alone" "action-retry" "$LIVEV"
      want AC10 "Y6 stopped desktop overlay hides Answer the gate" '.detail.answerHeadingShown' "false"
      want AC10 "Y6 stopped desktop overlay hides the gate answer input" '.detail.answerInputShown' "false"
      want AC4 "Y3 desktop overlay State uses the canonical word" \
        '.detail.stateValue' "Stopped · slot released"
      saysnt AC4 "Y6 stopped desktop overlay keeps Resume availability out of facts" \
        '.detail.factsText' "Resume: Not available"
      saysnt AC4 "Y6 stopped desktop overlay hides Resume availability in facts" \
        '.detail.factsText' "Resume: Available"
      says AC4 "Y6 stopped desktop overlay shows Resume availability in actions" \
        '.detail.actionsText' "Resume: Not available"
      says AC4 "Y6 non-card desktop halt uses plain reason words" \
        '.detail.factsText' "HaltStopped by you"
      want AC10 "Y6 desktop heartbeat uses clock words" '.detail.heartbeat' "05:00:45Z"
      want AC10 "Y6 desktop session output rows stay on one ellipsized line" \
        '[.detail.outputRowStyles[] | select(.whiteSpace != "nowrap" or .textOverflow != "ellipsis" or .height > (.lineHeight * 1.5))] | length' "0"
      equals AC5 "Y6 desktop output has exactly six rows" "6" "$(dq '.detail.outputRows | length')"
      equals AC5 "Y6 desktop output rows all carry a recorded time" "0" "$(dq '[.detail.outputRows[] | select(.time == "")] | length')"
      equals AC5 "Y6 desktop output rows strip Markdown delimiters" "0" "$(dq '[.detail.outputRows[] | select(.text | contains("**") or contains("__") or contains("`"))] | length')"
      if read_dom served PhoneDetail 0 4000 "&open=run-page&run=CDT-867" light "500,990" "frame-phone.html"; then
        PHONEV=$(dq '[.verbs[] | select(.disabled == false and .hidden == false) | .id] | join(",")')
        equals AC10 "the phone sheet offers the same actions as the desktop overlay" \
          "$LIVEV" "${PHONEV:-?}"
        want AC10 "Y6 stopped phone sheet paints Retry" '.pane.actShown' "true"
        want AC10 "Y6 stopped phone sheet hides the gate answer input" '.detail.answerInputShown' "false"
        want AC4 "Y3 phone overlay State uses the canonical word" \
          '.detail.stateValue' "Stopped · slot released"
        saysnt AC4 "Y6 stopped phone sheet keeps Resume availability out of facts" \
          '.detail.fieldsText' "Resume: Not available"
        saysnt AC4 "Y6 stopped phone sheet hides Resume availability in facts" \
          '.detail.fieldsText' "Resume: Available"
        says AC4 "Y6 stopped phone sheet shows Resume availability in actions" \
          '.detail.actionsText' "Resume: Not available"
        says AC4 "Y6 non-card phone halt uses plain reason words" \
          '.detail.fieldsText' "HaltStopped by you"
        want AC10 "Y6 phone heartbeat uses clock words" '.detail.heartbeat' "05:00:45Z"
        want AC10 "Y6 phone session output rows stay on one ellipsized line" \
          '[.detail.outputRowStyles[] | select(.whiteSpace != "nowrap" or .textOverflow != "ellipsis" or .height > (.lineHeight * 1.5))] | length' "0"
        equals AC5 "Y6 phone output has exactly six rows" "6" "$(dq '.detail.outputRows | length')"
        equals AC5 "Y6 phone output rows all carry a recorded time" "0" "$(dq '[.detail.outputRows[] | select(.time == "")] | length')"
        equals AC5 "Y6 phone output rows strip Markdown delimiters" "0" "$(dq '[.detail.outputRows[] | select(.text | contains("**") or contains("__") or contains("`"))] | length')"
        want AC7 "Y7 phone Retry and Session output use the mockup section gap" '.detail.outputHeading.marginTop' "10px"
        want AC7 "Y7 phone Retry and Session output keep a 10px gap" '.detail.outputHeading.gap' "10"
      fi
    fi
    # (2) A served collection, empty: the absence is speakable now.
    if read_dom empty Needs 0 3000; then
      says AC2 "a served empty inbox says so" '.regions.inbox' "Nothing needs you."
      says AC11 "the empty inbox is one quiet line" '.regions.inbox' "Nothing needs you."
      says AC11 "the empty pane shows its message only" '.regions.decision' "Nothing needs you. No run waits on a decision."
      want AC11 "the ruling box is not rendered for an empty pane" '.pane.rulingShown' "false"
      want AC11 "no Answer, Resume, Cancel, or Open run renders" '.pane.footShown' ""
    fi
    # AC11's other half, as DRIVER-RULING-904-RENDER-1 (D5) re-cuts it: the
    # pane carries ONE control set. Every halt this snapshot serves names no
    # gate, so the answer box stands down whole — its note field, its verb
    # picker, its Answer/Cancel/Open run row, and its refusal sentence all leave
    # the paint — and the card keeps its action cards with their primary verb.
    # The gate halt's full box is pinned on the source: the snapshot serves no
    # gate halt to paint.
    if read_dom served Runs 0 4000 "&filter=all"; then
      want AC4 "Y3 operator-stopped run is Done" \
        '[.stateReadings[] | select(.run == "CDT-867-r4") | .group] | join(",")' "done"
      want AC4 "Y3 operator-stopped run has the Stopped state" \
        '[.stateReadings[] | select(.run == "CDT-867-r4") | .state] | join(",")' "stopped"
      want AC4 "Y3 operator-stopped run is absent from Needs you" \
        '[.regions.needsRows[] | select(.run == "CDT-867-r4")] | length' "0"
    fi
    if read_dom empty Runs 0 3000; then
      says AC2 "a served empty list says so" '.regions.boardNone' "Nothing has run yet"
      want AC2 "the empty list row is painted" '.regions.boardNoneShown' "true"
    fi
    # AC7's empty-state alignment, measured: the list's empty line starts on the
    # head title's own x. The sheet pins the 24 px gutter
    # (`.runs-scroll .empty`); this proves the two boxes land on one edge, at
    # both desktop frames (the phone's head folds to its own 12 px gutter).
    for WSET in "1440,1043 1440" "1280,963 1280"; do
      WIN=${WSET%% *}
      WLABEL=${WSET##* }
      if read_dom empty Runs 0 3000 "" light "$WIN"; then
        NX=$(dq '.runs.noneTextX')
        HX=$(dq '.runs.listX')
        NS=$(dq '.runs.noneShown')
        if [ "$NS" = "true" ] \
          && awk -v a="${NX:-0}" -v b="${HX:-0}" \
            'BEGIN { d = a - b; if (d < 0) d = -d; exit !(a > 0 && b > 0 && d <= 0.5) }'; then
          row AC7 "the empty list line starts on the list gutter's x (${WLABEL} px)" \
            "one left edge, within 0.5 px" "empty x=$NX, head title x=$HX" PASS
        else
          row AC7 "the empty list line starts on the list gutter's x (${WLABEL} px)" \
            "one left edge, within 0.5 px" \
            "empty x=${NX:-none}, head title x=${HX:-none}, shown=$NS" FAIL
        fi
      fi
    done
    # (3) A failed read: a named error state, never the collection's empty words.
    if read_dom fail Runs 0 3000; then
      says AC2 "a failed read names the failure" '.regions.boardNone' "Could not load."
      saysnt AC2 "a failed read paints no empty collection" '.regions.boardNone' "Nothing has run yet"
    fi
    if read_dom fail Needs 0 3000; then
      says AC2 "a failed read words the pane's failure" '.regions.decision' "Could not load."
      says AC2 "a failed read words the list's failure" '.regions.inbox' "Could not load."
    fi
    # (4) The served snapshot: every audited screen, on the live shapes.
    for SCR in Needs Runs Kanban Timeline Today Chat Detail; do
      QS=""
      [ "$SCR" = Needs ] && QS="&open=needs-pick&run=CDT-845-r3"
      [ "$SCR" = Detail ] && QS="&open=run-page&run=CDT-867"
      if read_dom served "$SCR" 0 4000 "$QS"; then
        N=$(dq '.emptyBoxes | length')
        if [ "${N:-x}" = "0" ]; then
          row AC2 "$SCR paints no empty placeholder box" "none" "none" PASS
        else
          row AC2 "$SCR paints no empty placeholder box" "none" \
            "$N: $(dq '[.emptyBoxes[] | .sel] | join(",")')" FAIL
        fi
        if [ "$SCR" = "Today" ]; then
          want AC3 "Today paints its approved digest sentence" '.g5.today' "true"
        else
          want AC3 "$SCR paints no Today digest sentence" '.g5.today' "false"
        fi
        if [ "$SCR" = "Chat" ]; then
          want AC3 "Chat paints its approved runs-list sentence" '.g5.chatnote' "true"
        else
          want AC3 "$SCR paints no Chat runs-list sentence" '.g5.chatnote' "false"
        fi
        want AC3 "$SCR paints no Chat subline" '.g5.chatsub' "false"
        want AC3 "$SCR paints no ruling record sentence" '.g5.ruling' "false"
        want AC3 "$SCR paints no steer sentence" '.g5.steer' "false"
        want AC7 "$SCR prints no 0m age" '.zeroM' "0"
        if [ "$SCR" = "Needs" ]; then
          says AC4 "the Needs pane names the empty stopped-row state" '.regions.decision' "Nothing needs you."
          saysnt AC4 "the Needs pane drops the stale halt" '.regions.decision' "CDT-854"
        fi
        if [ "$SCR" = "Kanban" ]; then
          want AC7 "Board footer does not cover a card" '.regions.boardFooterOverlap' "false"
          want AC3 "Board keeps overflow rows scrollable" '.regions.boardScrollable' "true"
        fi
        if [ "$SCR" = "Timeline" ]; then
          saysnt AC4 "Timeline drops the outcome footer hint" '.regions.timeline' "one outcome bar per run"
          saysnt AC4 "Timeline paints no fixture footer" '.regions.timeline' "CDT-847"
          want AC7 "Timeline footer does not cover a lane" '.regions.timelineFooterOverlap' "false"
          want AC4 "Timeline paints every live lane" '.regions.timelineLanes' "$(dq '.regions.timelineExpected')"
          says AC4 "Timeline keeps the suspended live run" '.regions.timeline' "CDT-861"
          TL_QUIET=$(dq '[.regions.timelineLaneReadings[] | select(.quiet != "")] | length')
          equals AC4 "timeline lanes paint no quiet placeholder boxes" "0" "${TL_QUIET:-?}"
          TL_PAINTED=$(dq '[.regions.timelineLaneReadings[] | select((.nodes | length) > 0 and .quiet == "")] | length')
          want AC4 "timeline lanes paint phases where a span exists" \
            '([.regions.timelineLaneReadings[] | select((.nodes | length) > 0 and .quiet == "")] | length) > 0' "true"
          row_served_version AC4 "Timeline names the served plugin version"
          equals AC4 "Timeline defaults to the last 24 hours" "24h" "$(dq '.regions.timelineWindow.choice')"
          equals AC15 "the render exposes the snapshot recorded time" "$(jq -r '.provenance.recorded' "$SNAP")" "$(dq '.recorded')"
          want AC5 "Y6 light timeline root uses native light scrollbars" '.regions.rootColorScheme' "light"
          equals AC4 "Timeline labels fit without clipping or collisions" "0" "$(dq '.regions.timelineLabelIssues | length')"
          equals AC4 "Timeline bars, segments, and marks stay inside their tracks" "0" "$(dq '(.regions.timelineGeometryIssues // ["missing"]) | length')"
          equals AC4 "every Timeline row has a title" "0" "$(dq '[.regions.timelineLaneReadings[] | select((.subject // "") == "")] | length')"
          says AC4 "Timeline names the release watch" '.regions.timeline' "Release watch $LATEST_RELEASE"
          equals AC4 "Timeline has no ad hoc row keys or subjects" "0" "$(dq '[.regions.timelineLaneReadings[] | select(.key == "ad hoc" or .subject == "ad hoc")] | length')"
        fi
      fi
    done
    # (5) R5 (AC7/AC8), painted: the list as the approved mockup draws it — no
    # side panel, no invented label row, the footer hint, and the overlay as the
    # only detail surface.
    PHASE_EXPECTED=""
    if read_dom served Runs 0 4000 "&open=board-pick&filter=all&run=CDT-867"; then
      PHASE_EXPECTED=$(dq '.regions.phaseExpected')
      says AC3 "Runs release ID is its version" '.runs.rows' "$LATEST_RELEASE"
      says AC3 "Runs dogfood ID is readable" '.runs.rows' "dogfood-claude"
      says AC3 "Runs dogfood ID is readable" '.runs.rows' "dogfood-omp"
      want AC7 "the runs page paints no side panel" '.runs.drawer' "false"
      want AC7 "the approved list has no invented label row" '.runs.labelCells | length' "0"
      # The full-width law is measured against the page's own header row: the
      # list shares its left edge and its right edge, so nothing is reserved
      # for a second column.
      LW=$(dq '.runs.listW'); VW=$(dq '.runs.vw'); LX=$(dq '.runs.listX')
      HX=$(dq '.runs.headX'); HW=$(dq '.runs.headW'); CW=$(dq '.runs.cw')
      if awk -v x="$LX" -v w="$LW" -v hx="$HX" -v hw="$HW" 'BEGIN {
          dx = x - hx; if (dx < 0) dx = -dx;
          dr = (x + w) - (hx + hw); if (dr < 0) dr = -dr;
          exit !(x > 0 && w > 0 && dx <= 0.5 && dr <= 0.5) }'; then
        row AC7 "the list is the page's full width" \
          "the list box shares the header row's edges" \
          "list x=$LX w=$LW / head x=$HX w=$HW (vw=$VW cw=$CW)" PASS
      else
        row AC7 "the list is the page's full width" \
          "the list box shares the header row's edges" \
          "list x=${LX:-none} w=${LW:-none} / head x=${HX:-none} w=${HW:-none}" FAIL
      fi
      want AC7 "the footer hint is painted under the rows" '.runs.footShown' "true"
      says AC7 "the hint counts the runs" '.runs.foot' "run"
      says AC7 "the hint names the in-place overlay" '.runs.foot' \
        "click a row to open the run detail in place"
      says AC7 "the hint names the two keys" '.runs.foot' "opens the selected row"
      PHASE=$(dq '[.runs.rows[] | select((.phase.t // "") | startswith("phase ")) | .phase.t] | length')
      NROW=$(dq '.runs.rows | length')
      if [ "${PHASE:-0}" -gt 0 ] && [ "${PHASE:-0}" = "${PHASE_EXPECTED:-0}" ]; then
        row AC7 "every row labels its phase" "all $PHASE_EXPECTED phased rows read \"phase …\"" \
          "$PHASE rows" PASS
      else
        row AC7 "every row labels its phase" "all $PHASE_EXPECTED phased rows read \"phase …\"" \
          "${PHASE:-0} of ${PHASE_EXPECTED:-0}" FAIL
      fi
      TITLE=$(dq '[.runs.rows[] | select(.title | length > 0)] | length')
      if [ "${TITLE:-0}" = "${NROW:-0}" ] && [ "${NROW:-0}" -gt 0 ]; then
        row AC8 "every row carries its full subject" "all $NROW rows" \
          "$TITLE rows" PASS
      else
        row AC8 "every row carries its full subject" "all rows" \
          "${TITLE:-0} of ${NROW:-0}" FAIL
      fi
      says AC8 "Runs names the release watch" '.runs.rows' "Release watch $LATEST_RELEASE"
      equals AC8 "Runs has no ad hoc row keys or titles" "0" "$(dq '[.runs.rows[] | select(.key == "ad hoc" or .title == "ad hoc")] | length')"
    fi
    # (5b) AC8, measured, as DRIVER-RULING-904-RENDER-1 (D3) re-cuts it: the
    # Runs row's title cell is the artboard's one-line `.ti`
    # (docs/mockups/chief-linear/ui.css). A subject paints on ONE line; a
    # subject wider than its cell is closed by the ellipsis and the WHOLE
    # subject rides the cell's tooltip, so nothing is lost to the cut. Read at
    # 1440x900, 1280x820, and 390x844: chromium pays 143 px of window chrome to
    # --dump-dom (each desktop frame carries it) and clamps --window-size at
    # 500 px (so the phone read rides the conformance phone frame's true 390 px
    # iframe, the shape the shot lanes use).
    for WSET in "1440,1043 index.html 1440" "1280,963 index.html 1280" \
                "500,990 frame-phone.html 390"; do
      WIN=${WSET%% *}
      _rest=${WSET#* }
      PAGE=${_rest%% *}
      WLABEL=${_rest##* }
      if ! read_dom served Runs 0 4000 "&filter=all" light "$WIN" "$PAGE"; then
        row AC8 "the wrapped row title measures at ${WLABEL} px" \
          "the driver reports" "no reading" FAIL
        continue
      fi
      PHASE_EXPECTED=$(dq '.regions.phaseExpected')
      VW=$(dq '.runs.vw')
      LCHARS=$(dq '[.runs.rows[].subject.chars] | max // 0')
      # Every subject over 80 chars: one painted line, the cell's declared
      # ellipsis (nowrap + hidden + text-overflow), and the WHOLE subject on the
      # tooltip. A cell whose text is narrower than its box is proven complete
      # (sw <= cw); a cell that overflows is proven cut (sw > cw) and must
      # carry its full text in the tooltip.
      LONG=$(dq '[.runs.rows[].subject | select(.chars > 80)] | length')
      # A clipped nowrap cell answers two text rects for one painted line, so
      # the line count is the box: its height is one line of leading.
      MULTI=$(dq '[.runs.rows[].subject | select(.chars > 0)
        | select(.lh > 0 and .h > .lh + 1)] | length')
      WS=$(dq '[.runs.rows[].subject | .ws] | unique | join(",")')
      ELL=$(dq '[.runs.rows[].subject | select(.chars > 80 and .sw > .cw + 1)
        | select(.ell != "ellipsis" or .ovx != "hidden")] | length')
      NOTIP=$(dq '[.runs.rows[].subject
        | select(.chars > 80 and .sw > .cw + 1 and .tip != .t)] | length')
      OVER=$(dq '[.runs.rows[].subject | select(.chars > 80 and .sw > .cw + 1)] | length')
      if [ "$VW" = "$WLABEL" ] && [ "${LCHARS:-0}" -gt 80 ] \
        && [ "${LONG:-0}" -gt 0 ] && [ "${MULTI:-1}" = "0" ] \
        && [ "$WS" = "nowrap" ]; then
        row AC8 "the row title paints the subject on one line (${WLABEL} px)" \
          "over 80 chars, a one-line-tall box, white-space: nowrap" \
          "vw=$VW, longest ${LCHARS} chars, ${LONG} long, ${MULTI:-?} over one line, white-space: $WS" PASS
      else
        row AC8 "the row title paints the subject on one line (${WLABEL} px)" \
          "over 80 chars, a one-line-tall box, white-space: nowrap" \
          "vw=${VW:-?}, longest ${LCHARS:-0} chars, ${LONG:-0} long, ${MULTI:-?} over one line, white-space: ${WS:-none}" FAIL
      fi
      if [ "$WLABEL" != "390" ]; then
        want AC3 "run IDs stay unclipped without ellipsis (${WLABEL} px)" \
          '[.runs.rows[] | .keyBox | select(. != null) | select(.ws != "nowrap" or .ell != "clip" or .ovx != "visible")] | length' "0"
      fi
      NCELL=$(dq '[.runs.rows[].subject] | length')
      if [ "${NCELL:-0}" -gt 0 ] \
        && [ "${ELL:-1}" = "0" ] && [ "${NOTIP:-1}" = "0" ]; then
        row AC8 "an over-long subject is cut by the ellipsis and rides its tooltip (${WLABEL} px)" \
          "text-overflow: ellipsis over hidden overflow, tooltip = the full subject" \
          "$OVER of $NCELL cells cut, ${ELL:-?} unellipsized, ${NOTIP:-?} untitled" PASS
      else
        row AC8 "an over-long subject is cut by the ellipsis and rides its tooltip (${WLABEL} px)" \
          "text-overflow: ellipsis over hidden overflow, tooltip = the full subject" \
          "${OVER:-?} of ${NCELL:-0} cells cut, ${ELL:-?} unellipsized, ${NOTIP:-?} untitled" FAIL
      fi
      if [ "$WLABEL" = "390" ]; then
        want AC7 "phone Runs uses the mockup card rows" '.runs.phone' "true"
      else
      # Desktop column checks: the approved list has no separate label row.
      NROW=$(dq '.runs.rows | length')
      want AC7 "the desktop list has no invented label row" '.runs.labelCells | length' "0"
      NOCELL=$(dq '[.runs.rows[] | select((.reason.shown // false) == false
        or (.phase.shown // false) == false
        or (.host.shown // false) == false
        or (.age.shown // false) == false)] | length')
      if [ "${NROW:-0}" -gt 0 ] && [ "${NOCELL:-1}" = "0" ]; then
        row AC7 "every row paints its reason, phase, host, and age cells (${WLABEL} px)" \
          "all four cells visible in every row" "$NROW rows, 0 folded" PASS
      else
        row AC7 "every row paints its reason, phase, host, and age cells (${WLABEL} px)" \
          "all four cells visible in every row" \
          "${NOCELL:-?} of ${NROW:-0} rows fold a cell" FAIL
      fi
      # The labelled phase cell paints its WHOLE word: use the snapshot's
      # running row as the example, and no cell's content reaches past its box.
      PHASE_EXAMPLE=$(dq '[.runs.rows[] | select(.phase.t == ("phase " + env.LIVE_PHASE))] | length')
      PHASE_HID=$(dq '[.runs.rows[].phase | select((.shown // false) == false)] | length')
      PHASE_CUT=$(dq '[.runs.rows[].phase | select(.sw > .cw + 1)] | length')
      PHASE_WORD=$(dq '[.runs.rows[].phase | select((.t // "") | startswith("phase "))] | length')
      if [ "${NROW:-0}" -gt 0 ] && [ "${PHASE_EXAMPLE:-0}" -ge 1 ] \
        && [ "${PHASE_HID:-1}" = "0" ] && [ "${PHASE_CUT:-1}" = "0" ] \
        && [ "${PHASE_WORD:-0}" = "${PHASE_EXPECTED:-0}" ]; then
        row AC7 "the phase cell paints its whole word, \"phase $LIVE_PHASE\" included (${WLABEL} px)" \
          "every phase cell visible, whole, scrollWidth <= clientWidth" \
          "$PHASE_WORD of $NROW cells labelled, $PHASE_EXAMPLE read \"phase $LIVE_PHASE\", ${PHASE_CUT:-?} cut" PASS
      else
        row AC7 "the phase cell paints its whole word, \"phase $LIVE_PHASE\" included (${WLABEL} px)" \
          "every phase cell visible, whole, scrollWidth <= clientWidth" \
          "${PHASE_WORD:-?} of ${NROW:-0} labelled, ${PHASE_EXAMPLE:-0} \"phase $LIVE_PHASE\", ${PHASE_HID:-?} folded, ${PHASE_CUT:-?} cut" FAIL
      fi
      fi
    done
    # (6) AC9/AC10 on the overlay, painted from the snapshot: the premise
    # surface, the focus at open, and the completed run's verb row.
    if read_dom served Detail 0 4000 "&open=run-page&run=CDT-846"; then
      want AC10 "a completed run paints no enabled Stop" \
        '[.verbs[] | select(.id == "action-stop" and .disabled == false)] | length' "0"
      ND=$(dq '[.verbs[] | select(.disabled == true)] | length')
      NA=$(dq '[.verbs[] | select(.disabled == false)] | length')
      if [ "${NA:-0}" -le 2 ]; then
        row AC10 "the completed run's row paints only state-allowed verbs" \
          "at most two live verbs" "$ND disabled, $NA live" PASS
      else
        row AC10 "the completed run's row paints only state-allowed verbs" \
          "at most two live verbs" "${ND:-0} disabled, ${NA:-0} live" FAIL
      fi
      RSN=$(dq '.pane.reason')
      RSNLINES=short
      [ "${#RSN}" -gt 90 ] && RSNLINES=long
      if [ "$RSNLINES" = "short" ]; then
        row AC10 "the row's reason line is one short sentence, none when nothing is refused" \
          "silence, or 90 characters at most" "${#RSN} chars" PASS
      else
        row AC10 "the row's reason line is one short sentence, none when nothing is refused" \
          "silence, or 90 characters at most" "${#RSN} chars" FAIL
      fi
      want AC9 "opening moves focus into the dialog" '.focus.inDetail' "true"
      says AC9 "a served premise wears the code-box surface" \
        '.regions.premiseCls' "premise"
      saysnt AC9 "a served premise is not the plain loading line" \
        '.regions.premiseCls' "premise-plain"
    fi
    if read_dom flight Detail 5000 500 "&open=run-page&run=CDT-867"; then
      want AC9 "the in-flight premise is plain text, not the code box" \
        '.regions.premiseCls' "t2 premise premise-plain"
      want AC10 "no verb is enabled while the detail read is in flight" \
        '[.verbs[] | select(.disabled == false)] | length' "0"
      # DRIVER-RULING-904-RENDER-1 (D4): a row whose read is in flight darks
      # every verb and prints no verdict — the reason line speaks only after the
      # operator acts on a settled state.
      want AC10 "the in-flight row prints no reason line" '.pane.reason' ""
    fi
    # (7) AC13's chip tail and AC14's empty sections, painted.
    if read_dom served Chat 0 4000; then
      want AC13 "no chip tail compounds the ad hoc key with a phase" \
        '(.regions.chatMentions // "") | test("ad hoc (plan|implement|wrap|review|ship)")' "false"
      # DRIVER-RULING-904-RENDER-1 (D7): the node is ONE row of the same
      # two-column grid the Hosts, Slots, and Model rows ride — no heading
      # carries its value inline, its label sits on the label column and its
      # value on the value column, and the grid names it once.
      want AC13 "no heading carries the node value" '.regions.chatNodeHead' "null"
      NDUP=$(dq '(.regions.chatNodeRows | map(select(startswith("Node"))) | length)')
      equals AC13 "the fact grid names the node once" "1" "$NDUP"
      HOST=$(jq -r '.provenance.hostname' "$SNAP")
      equals AC13 "the Chat header uses the served hostname" "one thread with Chief · $HOST" "$(dq '.regions.chatHeader')"
      equals AC13 "the rail foot uses the served hostname" "$HOST" "$(dq '.regions.chatFoot')"
      equals AC13 "the node KV uses the served hostname" "$HOST" "$(dq '.regions.chatNodeValues[0]')"
      saysnt AC13 "the mention chip has no meaningless trailing dot" '.regions.chatMentions' "ad hoc ·"
      want AC6 "U4 desktop Chat shows only live status and hint" \
        '(.regions.chatMessages == 2)
         and (.regions.chatBubbles[0] | test("No open halt. 1 run is running"))
         and (.regions.chatBubbles[1] == "Running: CDT-904")
         and (.regions.chatMetas[0] == "current run")
         and (.regions.chatEmpty != null and (.regions.chatEmpty | test("⌘K"))
           and (.regions.chatEmpty | test("Tap \\+")) | not)' "true"
      want AC6 "U4 desktop Chat carries no scripted conversation" \
        '(.regions.chatThread | test("What is running now|Start the next ticket|Start CDT-847|Leave 854 to me") | not)' "true"
      NLABEL=$(dq '[.regions.chatKv[] | select(.tag == "DT")] | length')
      LXS=$(dq '[.regions.chatKv[] | select(.tag == "DT") | .x] | unique | join(",")')
      VXS=$(dq '[.regions.chatKv[] | select(.tag == "DD") | .x] | unique | join(",")')
      NLX=$(dq '[.regions.chatKv[] | select(.tag == "DT") | .x] | unique | length')
      NVX=$(dq '[.regions.chatKv[] | select(.tag == "DD") | .x] | unique | length')
      if [ "${NLABEL:-0}" -gt 1 ] && [ "${NLX:-x}" = "1" ] && [ "${NVX:-x}" = "1" ]; then
        row AC13 "the node's row shares the grid's two columns" \
          "every label on one x, every value on one x" \
          "$NLABEL rows: labels at $LXS, values at $VXS" PASS
      else
        row AC13 "the node's row shares the grid's two columns" \
          "every label on one x, every value on one x" \
          "${NLABEL:-0} rows: ${NLX:-?} label x ($LXS), ${NVX:-?} value x ($VXS)" FAIL
      fi
      want AC13 "Chat restores the 20 px gap above the node facts" \
        '.regions.chatSpacing.gap >= 20' "true"
      equals AC13 "Chat shows live slot use" "$SLOT_USE_EXPECTED" \
        "$(dq '[.regions.chatNodeValues[] | select(test("in use"))] | first // ""')"
      saysnt AC13 "Chat prints no slot history" '.regions.chatMentions' "granted"
      saysnt AC13 "Chat prints no released history" '.regions.chatMentions' "released"
      saysnt AC17 "Chat omits an unmentioned ticketless run" '.regions.chatMentions' "Setup probe (native runner)"
      saysnt AC13 "Chat has no untitled no-ticket chip" '.regions.chatMentions' "no ticket"
    fi
    if read_dom served PhoneNeeds 0 4000; then
      saysnt AC6 "the phone ad hoc row has no meaningless trailing dot" \
        '(.regions.phoneCards | join(" "))' "ad hoc ·"
    fi
    if read_dom served Today 0 4000; then
      QUIET=$(dq '[.today[] | select(.rows == 0 and .words <= 30)] | length')
      equals AC14 "no Today section is a bare label" "0" "$QUIET"
      BARE=$(dq '[.today[] | select(.box == true and .rows == 0 and .empty == false and .words <= 30)] | length')
      equals AC14 "no Today box paints empty" "0" "$BARE"
      # CDT-904 recovery r3 (D2): "working" is the Runs page's Running group.
      # Mirror ticketRows and runStateKey, including release episodes; runKey
      # names a release watch by its version and a ticket row by its ticket.
      WORKING_KEYS=$(jq -r '
        def key: if (.state // "") == "" then "new"
          elif (.state | startswith("halted:")) then "halted" else .state end;
        def stopped: key == "halted" and .halt != null and .halt.reason == "operator_halt";
        def live: if .archived then false
          elif key == "running" or key == "claimed" or key == "suspended" then true
          elif key == "halted" then .halt != null and .halt.reason != "operator_halt"
          else false end;
        .docs["/v1/runs"].runs as $runs | .docs["/v1/checks"].checks as $checks
        | [$runs[] as $r
          | ($r | key) as $k
          | ($r | stopped) as $stop
          | ($r | live) as $live
          | (($k == "running") and ([$checks[] | select(.run_id == $r.run_id
              and ((.stalled == true) or (.no_progress == true)))] | length > 0)) as $stalled
          | (($r.needs_operator == true)
              and (($k == "halted" and (($r.shipped_version // "") != "")) | not)
              and ($stop | not)) as $needs
          | select((($r.superseded_by // "") == "" or $k == "running" or $k == "claimed"
              or $k == "suspended" or $needs) and ($needs | not) and ($stop | not)
            and (if ($r.release != null and (($r.release.version // "") != "")
                and $r.needs_operator != true) then
              ($r.archived // false) == false
              and $r.slot != "waiting"
              and $k != "completed" and $k != "failed"
              and $k != "operator_halted" and $k != "stopped"
            elif $stalled then true
            elif $r.slot == "waiting" then false
            else $k == "running" or $k == "claimed"
              or ($k == "halted" and $r.halt.reason == "stalled") end))
          | (if ($r.release != null and (($r.release.version // "") != "")) then $r.release.version
            else ($r.ticket // $r.run_id) end)] | join(" ")' "$SNAP")
      WORKING_EXPECTED=$(printf '%s' "$WORKING_KEYS" | wc -w)
      SHIPS_EXPECTED=$(dq '[.today[] | select(.label == "Ships that landed") | .rows] | first // 0')
      WC=$(dq '.regions.todayWorking | capture("^(?<n>[0-9]+) run") | .n')
      equals AC14 "the Working stanza counts the running rows" "$WORKING_EXPECTED" "${WC:-none}"
      WC_COUNT=$(dq '.regions.todayCounts | capture("(?<n>[0-9]+)running now") | .n')
      equals AC14 "the Today count row counts the same working runs" "$WORKING_EXPECTED" "${WC_COUNT:-none}"
      want AC14 "the Working stanza uses the compact count and Timeline link" \
        '.regions.todayWorking | test("^[0-9]+ runs? working · Open Timeline$")' "true"
      saysnt AC14 "the Working stanza names no suspended run" \
        '.regions.todayWorking' "CDT-861"
      says AC14 "the Today count row names the folded working count" \
        '.regions.todayCounts' "${WORKING_EXPECTED}running now"
      saysnt AC14 "the Today count row excludes the suspended run" \
        '.regions.todayCounts' "$((WORKING_EXPECTED + 1))running now"
      says AC14 "Today names the current release watch" '.regions.todayShips' "$LATEST_RELEASE"
      want AC14 "Today has no ad hoc queued row" '.regions.todayHalts | test("ad hoc\\s+Queued")' "false"
      want AC7 "T6 Today decision text leaves the pill wording to the pill" \
        '[.today[] | select(.label == "Decisions answered today") | .items[]
          | select(.tag == "by the autopilot") | (.title | test("by the autopilot") | not)] | all' "true"
    fi

    # DRIVER-RULING-904-REVIEW-6: real spans, one real bar, no synthetic ladder.
    if read_dom served Timeline 0 4000 ""; then
      want AC4 "U1 Timeline header counts the same ticket-folded set as Today" \
        '. as $r | $r.regions.ticketCount as $n
         | $n != null and ($r.regions.runsHeader | startswith("All · \($n) runs"))' "true"
      TL_REAL_N=$(dq '[.regions.timelineLaneReadings[] | select(.key == "CDT-904") | .nodes | length] | first // 0')
      equals AC4 "Y1 a run with a real span draws one bar" "1" "${TL_REAL_N:-?}"
      TL_REAL_OUTCOME=$(dq '[.regions.timelineLaneReadings[] | select(.key == "CDT-904") | .outcomes[0].text] | first // ""')
      equals AC4 "Y1 the bar carries the served outcome" "Running" "${TL_REAL_OUTCOME:-none}"
      TL_PHASE_LABELS=$(dq '[.regions.timelineLaneReadings[].nodes[] | select(.phase != "")] | length')
      equals AC4 "Y1 live bars carry no phase label" "0" "${TL_PHASE_LABELS:-?}"
      TL_BAR_SHAPE=$(dq '[.regions.timelineLaneReadings[] | select((.nodes | length) != 1 or (.outcomes | length) != 1)] | length')
      equals AC4 "Y1 every live lane has one visible outcome bar" "0" "${TL_BAR_SHAPE:-?}"
      TL_SYNTHETIC=$(dq '[.regions.timelineLaneReadings[].nodes[] | select(.synthetic == true)] | length')
      equals AC4 "Y1 no synthetic plan/build/review/ship ladder is painted" "0" "${TL_SYNTHETIC:-?}"
      TL_RELEASE=$(dq '[.regions.timelineLaneReadings[] | select(.key == "'"$LATEST_RELEASE"'") | .outcomes[0].text] | first // ""')
      equals AC4 "Y1 release watch reads Completed" "Completed" "${TL_RELEASE-none}"
      TL_RELEASE_PHASE=$(dq '[.regions.timelineLaneReadings[] | select(.key == "'"$LATEST_RELEASE"'") | .nodes[0].phase] | first // ""')
      equals AC4 "Y1 a release watch has no phase cell" "" "${TL_RELEASE_PHASE-none}"
      TL_OVERLAP=$(dq '[.regions.timelineLaneReadings[] | select(.key == "CDT-867" or .key == "CDT-861") | select(.nodes | length > 0)] | length')
      equals AC4 "Y1 CDT-867 and CDT-861 overlap the window and draw bars" "2" "${TL_OVERLAP:-?}"
      TL_OLD=$(dq '[.regions.timelineLaneReadings[] | select(.key == "CDT-915" or .key == "v2.10.43") | select(.nodes | length > 0)] | length')
      equals AC4 "Y1 runs without a span in the window get no box" "0" "${TL_OLD:-?}"
      TL_TICKS=$(dq '[.regions.timelineWindow.ticks[] | select(test("([0-9]{2}:00)$") | not)] | length')
      equals AC4 "Y1 timeline ticks are round hours" "0" "${TL_TICKS:-?}"
      want AC4 "Y1 timeline includes multiple round-hour ticks" '.regions.timelineWindow.ticks | length >= 2' "true"
      want AC4 "Y1 timeline window boundaries are hour-aligned" '(.regions.timelineWindow.start % 3600000) == 0 and (.regions.timelineWindow.end % 3600000) == 0 and (.regions.timelineWindow.end - .regions.timelineWindow.start) == 86400000' "true"
      want AC4 "Y1 exact-hour window keeps now inside the grid" '(.regions.timelineBoundaryProbe.nowPct >= 0 and .regions.timelineBoundaryProbe.nowPct < 100)' "true"
      want AC4 "Y1 timeline ticks include both hour-aligned boundaries" '(. as $root | $root.regions.timelineBoundaryProbe.ticks | index($root.regions.timelineBoundaryProbe.start) != null) and (. as $root | $root.regions.timelineBoundaryProbe.ticks | index($root.regions.timelineBoundaryProbe.end) != null)' "true"
      TL_MOCKUP_TITLE=$(dq '[.regions.timelineLaneReadings[] | select(.key == "CDT-904" or .key == "CDT-733") | select(.keyW != 64 or .subjectW < 160)] | length')
      equals AC4 "Y1 timeline title column matches the mockup key and title widths" "0" "${TL_MOCKUP_TITLE:-?}"
      TL_TITLE_X=$(dq '[.regions.timelineLaneReadings[].subjectX] | unique | length')
      equals AC4 "Y1 timeline uses one fixed title x" "1" "${TL_TITLE_X:-?}"
      TL_KEY_BAD=$(dq '[.regions.timelineLaneReadings[] | select((.key | length) > 15) | select(.keyWs != "nowrap" or .keyEll != "clip" or .keyOverflow != "visible" or .keyTip != .key)] | length')
      equals AC4 "Y1 long timeline keys stay readable with full-key tooltips" "0" "${TL_KEY_BAD:-?}"
      TL_TITLE_GEOMETRY=$(dq '[.regions.timelineLaneReadings[] | select(.whoW != 300 or (.whoRight - .whoPadRight - .subjectRight) > 0.5 or (.whoRight - .whoPadRight - .subjectRight) < -0.5 or .subjectW < 120)] | length')
      equals AC4 "Y1 timeline title column matches the mockup 300px geometry" "0" "${TL_TITLE_GEOMETRY:-?}"
      TL_STYLE=$(dq '.regions.timelineStyleIssues | length')
      equals AC4 "Y1 light timeline segments use muted mockup colors" "0" "${TL_STYLE:-?}"
      want AC4 "T1 running and finished runs draw visible bars" \
        '[.regions.timelineLaneReadings[] | select(.key == "CDT-821" or .key == "CDT-852" or .key == "CDT-851" or .key == "CDT-904" or .key == "CDT-862")
          | select((.nodes | length) == 1 and .nodes[0].w > 3
            and (.outcomes[0].barEnd - .outcomes[0].barStart) > 0.2)] | length == 5' "true"
      want AC4 "T2 release-watch row draws a short filled bar" \
        '[.regions.timelineLaneReadings[] | select(.key == env.LATEST_RELEASE) | .nodes[0] | select(.w >= 20)] | length == 1' "true"
      want AC4 "T3 Timeline lists CDT-956 once" \
        '[.regions.timelineLaneReadings[] | select(.key == "CDT-956")] | length == 1' "true"
      want AC4 "T3 Timeline shows one lane per ticket" \
        '([.regions.timelineLaneReadings[].key] | unique | length) == (.regions.timelineLaneReadings | length)' "true"
    fi
    if read_dom served Timeline 0 4000 "" dark; then
      TL_DARK_STYLE=$(dq '.regions.timelineStyleIssues | length')
      equals AC4 "Y1 dark timeline segments use muted mockup colors" "0" "${TL_DARK_STYLE:-?}"
      equals AC4 "T2 dark timeline bars carry the muted grey fill" "0" "${TL_DARK_STYLE:-?}"
      TL_DARK_TICKS=$(dq '[.regions.timelineWindow.ticks[] | select(test("([0-9]{2}:00)$") | not)] | length')
      equals AC4 "Y1 dark timeline ticks stay on round hours" "0" "${TL_DARK_TICKS:-?}"
      want AC5 "Y6 dark timeline root uses native dark scrollbars" '.regions.rootColorScheme' "dark"
      want AC4 "Y1 dark timeline window stays hour-aligned" '(.regions.timelineWindow.start % 3600000) == 0 and (.regions.timelineWindow.end % 3600000) == 0' "true"
    fi
    if read_dom served Today 0 4000 ""; then
      want AC3 "Y2 stopped run is not Needs an answer" \
        '[.today[] | select(.label == "Needs an answer") | .rows] | first // 0' "0"
      want AC4 "Y3 stopped run is Done in the shared grouping" \
        '[.stateReadings[] | select(.run == "CDT-867-r4") | .group] | join(",")' "done"
      want AC5 "Y5 Today decisions are newest-first" \
        '[.today[] | select(.label == "Decisions answered today") | .items[]] as $items
         | ($items | length) > 0 and ([$items[].time] == ([$items[].time] | sort | reverse))' "true"
      want AC5 "Y5 Today decision rows have no status icons" \
        '[.today[] | select(.label == "Decisions answered today") | .items[]] as $items
         | ($items | length) > 0 and ([$items[].icons] | add == 0)' "true"
      want AC5 "U1 Today tile counts the ticket-folded set" \
        '. as $root | $root.regions.ticketCount as $n
         | $n != null and $n > 0
           and ($root.regions.todayCounts | startswith("\($n)all runs"))' "true"
      want AC5 "U2 Today shows five decisions and a Show all link" \
        '. as $root | .today[] | select(.label == "Decisions answered today") as $sec
         | $root.regions.todayShowAll as $link
         | ($sec.rows == 5) and ($link != null)
           and ($link | test("^Show all [0-9]+$"))
           and ($root.regions.todayCounts
             | contains(($link | capture("(?<n>[0-9]+)").n) + "answered today"))' "true"
      want AC5 "U2 Ships that landed and Working now stay above the fold" \
        '. as $root | [.today[] | select(.label == "Ships that landed" or .label == "Working now")
         | select(.top == null or .bottom == null or .top <= 0 or .bottom > $root.vh)] | length == 0' "true"
    fi
    if read_dom showall Today 0 4000 ""; then
      want AC5 "U2 Show all expands the decisions list in place" \
        '. as $root | ($root.today[] | select(.label == "Decisions answered today") | .rows) as $rows
         | ($root.regions.todayCounts | capture("(?<n>[0-9]+)answered today").n | tonumber) as $total
         | $total > 5 and $rows == $total and $root.regions.todayShowAll == "Show fewer"' "true"
    fi
    if read_dom served Runs 0 4000 "&filter=all"; then
      want AC3 "Y2 release watch has its deploy reason" \
        '([.runs.rows[] | select(.key == "v2.10.43") | .reason.t] | join(" ") | contains("Deploy blocked"))' "true"
      want AC3 "Y2 release watch names its resume refusal" \
        '([.runs.rows[] | select(.key == "v2.10.43") | .reason.t] | join(" ") | contains("resume refused"))' "true"
      want AC3 "review-5 Runs release watch has a state cell" \
        '[.runs.rows[] | select(.key == "v2.10.43") | .state] | join(",")' "Completed"
      want AC3 "Y2 release watch has an age" \
        '([.runs.rows[] | select(.key == "v2.10.43") | .age.t] | join("") | length) > 0' "true"
      want AC4 "Y3 List shipped halt uses the Board's shipped version" \
        '[.runs.rows[] | select(.run == "CDT-845-r4") | .reason.t] | join(",")' "Shipped v2.10.44"
      want AC4 "review-5 shipped premise halt stays in Done" \
        '[.stateReadings[] | select(.run == "CDT-917-r3" or .run == "CDT-917-r4") | .group] | unique | join(",")' "done"
      want AC4 "review-5 shipped premise halt has one shipped state" \
        '[.stateReadings[] | select(.run == "CDT-917-r3" or .run == "CDT-917-r4") | .state] | unique | join(",")' "shipped"
      want AC4 "review-5 shipped premise halt prints Shipped" \
        '[.stateReadings[] | select(.run == "CDT-917-r3" or .run == "CDT-917-r4") | .form] | unique | join(",")' "Shipped"
      want AC4 "T3 List lists CDT-956 once" \
        '[.runs.rows[] | select(.key == "CDT-956")] | length == 1' "true"
      want AC4 "T3 List shows one row per ticket" \
        '([.runs.rows[].key] | unique | length) == (.runs.rows | length)' "true"
      want AC4 "U1 Runs header counts the same ticket-folded set as Today" \
        '. as $r | $r.regions.ticketCount as $n
         | $n != null and $r.regions.runsHeader == ("All · " + ($n | tostring) + " runs")' "true"
      want AC4 "U5 List phase names are lowercase" \
        '[.runs.rows[] | select(.phase.t != "") | select(.phase.t | test("^phase [A-Z]"))] | length == 0' "true"
      want AC7 "T4 list running rows show current-stint elapsed time" \
        '([.runs.rows[] | select(.key == "CDT-904") | .age.t] | unique) == ["37m"]' "true"
      want AC7 "T4 resumed multi-stint row uses the latest resume in List" \
        '([.runs.rows[] | select(.run == "CDT-904-r3") | .age.t] | unique) == ["37m"]
         and ([.runs.rows[] | select(.run == "CDT-904-r3") | .reason.t] | join(" ") | test("Stint 14"))' "true"
      want AC7 "T5 List and Board share the served stint reading" \
        '([.runs.rows[] | select(.key == "CDT-904") | .reason.t] | join(" ") | test("Stint 14"))' "true"
    fi
    if read_dom stale Runs 0 4000 "&filter=all"; then
      want AC7 "T4 stale heartbeat does not replace real last output" \
        '([.runs.rows[] | select(.run == "CDT-904-r3") | .reason.t] | join(" ") | contains("last output 1h ago"))' "true"
      saysnt AC7 "T4 stale heartbeat does not print a fresh last output" \
        '[.runs.rows[] | select(.run == "CDT-904-r3") | .reason.t] | join(" ")' "<1m ago"
      want AC7 "T4 stale scenario keeps current-stint age cells" \
        '([.runs.rows[] | select(.run == "CDT-904-r3") | .age.t] | unique) == ["37m"]' "true"
    fi
    if read_dom missing Runs 0 4000 "&filter=all"; then
      want AC7 "T4 missing progress omits last output but keeps the stint" \
        '([.runs.rows[] | select(.run == "CDT-904-r3") | .reason.t] | join(" ")
          | contains("Stint 14") and (contains("last output") | not))' "true"
      want AC7 "T4 missing progress keeps the current-stint age cell" \
        '([.runs.rows[] | select(.run == "CDT-904-r3") | .age.t] | unique) == ["37m"]' "true"
    fi
    if read_dom served Kanban 0 4000 "&filter=all"; then
      want AC4 "U1 Board header counts the same ticket-folded set as Today" \
        '. as $r | $r.regions.ticketCount as $n
         | $n != null and $r.regions.runsHeader == ("All · " + ($n | tostring) + " runs")' "true"
      want AC4 "U5 Board phase names are lowercase" \
        '([.boardCards[].cards[] | select(.state | test("^(Scope|Plan|Implement|Build|Review|Ship|Wrap|Tech Lead review|QA)\\b"))] | length == 0)
         and ([.boardCards[].cards[] | select(.run == "CDT-904-r3") | .state | select(startswith("plan "))] | length == 1)' "true"
      want AC4 "Y4 CDT-918 Done card names its shipped version" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "CDT-918") | .state] | join(",")' "Shipped v2.10.43"
      want AC4 "Y4 CDT-863 Done card names its shipped version" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "CDT-863") | .state] | join(",")' "Shipped v2.10.42"
      want AC4 "Y4 CDT-885 attempt Done card names its shipped version" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "CDT-885-r2") | .state] | join(",")' "Shipped v2.10.41"
      want AC4 "Y4 operator-stopped card is Done and Stopped" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "CDT-867-r4") | .state] | join(",")' "Stopped"
      want AC4 "Y4 operator-stopped card is absent from Needs you" \
        '[.boardCards[] | select(.group | startswith("Needs you")) | .cards[] | select(.run == "CDT-867-r4")] | length' "0"
      want AC3 "Y3 release watch board state is Completed" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "postrelease:v2.10.55") | .state] | join(",")' "Completed"
      want AC4 "Y3 unshipped stopped Done card uses the canonical state" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "CDT-874-r2") | .state] | join(",")' "Stopped"
      want AC4 "Y3 unshipped dogfood Done card uses the canonical state" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "dogfood-host-smoke-claude-code") | .state] | join(",")' "Stopped"
      want AC4 "Y3 unshipped completed Done card uses the canonical state" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "devteam-setup-probe") | .state] | join(",")' "Completed"
      want AC4 "Y3 Running card keeps phase, stint, and age" \
        '[.boardCards[] | select(.group | startswith("Running")) | .cards[] | select(.run == env.LIVE_RUN_ID) | .state
          | (env.LIVE_PHASE + " · stint " + env.LIVE_STINT + " · ") as $prefix
          | startswith($prefix) and (ltrimstr($prefix) | length > 0)] | first // false' "true"
      want AC4 "Y3 Suspended card uses the canonical state instead of its phase" \
        '[.boardCards[] | select(.group | startswith("Suspended")) | .cards[] | select(.run == "CDT-861-r2") | .state
          | test("^Suspended") and (env.SUSPENDED_PHASE == "" or (contains(env.SUSPENDED_PHASE) | not))] | first // false' "true"
      want AC4 "Y3 CDT-919 long test name wraps inside its card" \
        '[.boardCards[].cards[] | select(.run == "CDT-919")] as $cards
         | ($cards | length) == 1 and $cards[0].overflowWrap == "anywhere"
           and $cards[0].wordBreak == "break-word"
           and $cards[0].whiteSpace == "normal"
           and $cards[0].textRight <= ($cards[0].cardRight + 1)' "true"
      want AC4 "review-5 board keeps the shipped halt in Done" \
        '[.boardCards[] | select(.group | startswith("Done")) | .cards[] | select(.run == "CDT-917-r3" or .run == "CDT-917-r4") | .state] | unique | join(",")' "Shipped v2.10.40"
      want AC4 "review-5 board keeps the shipped halt out of Needs you" \
        '[.boardCards[] | select(.group | startswith("Needs you")) | .cards[] | select(.run == "CDT-917-r3" or .run == "CDT-917-r4")] | length' "0"
      want AC7 "T5 Board shares the served stint reading" \
        '([.boardCards[] | select(.group | startswith("Running")) | .cards[] | select(.run == "CDT-904-r3") | .state] | join(" ") | test("stint 14"))' "true"
      want AC7 "T9 board keeps attempt out of the clamped title" \
        '[.boardCards[].cards[] | select(.run == "CDT-904-r3") | .title | select(test("attempt") | not)] | length == 1' "true"
      want AC7 "T9 board puts attempt and stint on the meta line" \
        '[.boardCards[].cards[] | select(.run == "CDT-904-r3") | .state | select(test("stint 14") and test("attempt 3"))] | length == 1' "true"
      want AC7 "T4 resumed multi-stint row uses the latest resume in Board" \
        '[.boardCards[].cards[] | select(.run == "CDT-904-r3") | .state
          | select(test("stint 14") and test("attempt 3") and test("37m"))] | length == 1' "true"
    fi
    if read_dom served PhoneRuns 0 4000 "" light "500,990" "frame-phone.html"; then
      want AC4 "Y3 phone Runs prints the canonical shipped state" \
        '[.runs.rows[] | select(.key | startswith("CDT-917")) | .state] | unique | join(",")' "Shipped"
    fi
    if read_dom served PhoneToday 0 4000 "" light "500,990" "frame-phone.html"; then
      want AC7 "T7 phone Today drops the meaningless header count" \
        '(.regions.phoneHeader.shown | not) and (.regions.phoneHeader.text == "")' "true"
      want AC7 "T7 phone Today shows the desktop digest sections stacked" \
        '[.today[].label] | join("|")' "Needs an answer|Decisions answered today|Ships that landed|Working now"
      want AC7 "T7 phone Today shows five stat tiles two per row" \
        '(.regions.todayStats | length) == 5
         and ([.regions.todayStats[].label] | join("|")) == "all runs|open halts|answered today|ships landed|running now"
         and (.regions.todayStats[0].y == .regions.todayStats[1].y and .regions.todayStats[0].x != .regions.todayStats[1].x)
         and (.regions.todayStats[2].y > .regions.todayStats[0].y and .regions.todayStats[2].y == .regions.todayStats[3].y)
         and (.regions.todayStats[4].y > .regions.todayStats[2].y)
         and (.regions.todayStats[4].w > (.regions.todayStats[0].w * 1.5))' "true"
      want AC7 "T7 phone Today lists no running-run cards or action verbs" \
        '(.regions.phoneCards | length) == 0
         and (([.today[].items[].title] | join(" ")) | test("Suspend|Stop run") | not)' "true"
      want AC5 "U2 phone Today shows a Show all link matching the count" \
        '. as $root | .today[] | select(.label == "Decisions answered today") as $sec
         | $root.regions.todayShowAll as $link
         | ($sec.rows == 5) and ($link != null) and ($link | test("^Show all [0-9]+$"))
           and ($root.regions.todayCounts
             | contains(($link | capture("(?<n>[0-9]+)").n) + "answered today"))' "true"
      says AC5 "Y5 phone Today uses the digest ship count" \
        '.regions.todayCounts' "${SHIPS_EXPECTED}ships landed"
      saysnt AC5 "Y5 phone Today omits the stopped needs card" \
        '.regions.todayHalts' "CDT-867"
      want AC5 "Y5 phone Today uses the same compact Working line" \
        '.regions.todayWorking | test("^[0-9]+ runs? working · Open Timeline$")' "true"
    fi
    if read_dom showall PhoneToday 0 4000 "" light "500,990" "frame-phone.html"; then
      want AC5 "U2 phone Show all expands the decisions list in place" \
        '. as $root | ($root.today[] | select(.label == "Decisions answered today") | .rows) as $rows
         | ($root.regions.todayCounts | capture("(?<n>[0-9]+)answered today").n | tonumber) as $total
         | $total > 5 and $rows == $total and $root.regions.todayShowAll == "Show fewer"' "true"
    fi
    if read_dom served PhoneChat 0 4000 "" light "500,990" "frame-phone.html"; then
      want AC6 "U4 phone Chat renders only live status and its chips" \
        '(.regions.phoneChat.messages == 2 and .regions.phoneChat.cards == 0 and .regions.phoneChat.overflowY == "auto")' "true"
      want AC6 "T8 phone Chat docks the composer above the tab bar" \
        '(((.regions.phoneChat.railTop - .regions.phoneChat.composerBottom) | fabs) <= 1
          and .regions.phoneChat.composerLeft <= 1
          and .regions.phoneChat.composerRight >= (.vw - 1))' "true"
      want AC6 "T8 phone Chat thread ends above the composer" \
        '.regions.phoneChat.lastMessageBottom <= .regions.phoneChat.composerTop' "true"
      want AC6 "T8 phone Chat first bubble reads live state with no false halt" \
        '(.regions.phoneChat.bubbles[0] | test("halted · operator halt") | not)
         and (.regions.phoneChat.bubbles[0] | test("CDT-821") | not)
         and (.regions.phoneChat.bubbles[0] | test("No open halt. 1 run is running"))' "true"
      want AC6 "U4 status subtitle agrees with the running count" \
        '(.regions.phoneChat.metas[0] == "current run")' "true"
      want AC6 "U4 phone Chat chips read Running: on one line" \
        '(.regions.phoneChat.bubbles[1] == "Running: CDT-904")
         and (.regions.phoneChat.bubbles[1] | test("— running") | not)' "true"
      want AC6 "T8 phone Chat current runs lists every running run" \
        '(.regions.phoneChat.chips | index("CDT-904-r3") != null)
         and (.regions.phoneChat.chips | length == 1)' "true"
      want AC6 "U4 phone Chat hint names Tap + and avoids ⌘K" \
        '(.regions.phoneChat.hint | startswith("No messages yet. Tap +"))
         and (.regions.phoneChat.hint | test("⌘K") | not)
         and (.regions.phoneChat.hintBottom <= .regions.phoneChat.composerTop)' "true"
      want AC6 "U4 phone Chat thread carries no scripted conversation" \
        '(.regions.chatThread | test("What is running now|Start the next ticket|Start CDT-847|Leave 854 to me") | not)' "true"
      want AC5 "Y6 light phone Chat root uses native light scrollbars" '.regions.rootColorScheme' "light"
    fi
    if read_dom served PhoneChat 0 4000 "" dark "500,990" "frame-phone.html"; then
      want AC5 "Y6 dark phone Chat root uses native dark scrollbars" '.regions.rootColorScheme' "dark"
      want AC6 "Y6 dark phone Chat keeps the conversation thread" \
        '(.regions.phoneChat.messages == 2 and .regions.phoneChat.cards == 0)' "true"
    fi
    if read_dom served Runs 0 4000 "&filter=all" dark; then
      want AC5 "Y6 dark runs list root uses native dark scrollbars" '.regions.rootColorScheme' "dark"
    fi
    for WSET in "1440,1043 1440" "1280,963 1280"; do
      WIN=${WSET%% *}; WLABEL=${WSET##* }
      if read_dom served Today 0 4000 "" light "$WIN"; then
        STAT_LINES=$(dq '[.regions.todayStats[] | select(.lines != 1)] | length')
        equals AC8 "every Today stat label is one line (${WLABEL} px)" "0" "${STAT_LINES:-?}"
        STAT_LABELS=$(dq '[.regions.todayStats[].label] | join("|")')
        equals AC8 "the Today stat labels are short operator words (${WLABEL} px)" \
          "all runs|open halts|answered today|ships landed|running now" "${STAT_LABELS:-?}"
      fi
    done
    # AC12 in dark, pinned on a real Needs-you fixture row: the live snapshot
    # intentionally has no open Needs-you row after R5.
    if read_dom fixture Needs 0 4000 "&open=needs-halt&run=cdt-671-progress-signal" dark; then
      RING=$(dq '.radio.outline')
      if [ -n "$RING" ] && [ "$RING" != "null" ] && [ "$RING" != "none" ]; then
        row AC12 "the chosen radio is ringed on the dark surface" \
          "a visible outline" "$RING" PASS
      else
        row AC12 "the chosen radio is ringed on the dark surface" \
          "a visible outline" "${RING:-no chosen radio}" FAIL
      fi
      DUPS=$(dq '(.facts | length) - (.facts | unique | length)')
      equals AC12 "the card prints no repeated fact term" "0" "$DUPS"
    fi
    for WSET in "1440,1043 1440" "1280,963 1280"; do
      WIN=${WSET%% *}; WLABEL=${WSET##* }
      if read_dom served Detail 0 4000 "&open=run-page&run=CDT-867" dark "$WIN"; then
        want AC5 "the dark Session output uses the dark color scheme (${WLABEL} px)" \
          '.detail.logStyle.colorScheme' "dark"
        want AC5 "the dark Session output uses a dark scrollbar (${WLABEL} px)" \
          '.detail.logStyle.scrollbarWidth' "thin"
        want AC5 "the dark Session output keeps the dark sunk surface (${WLABEL} px)" \
          '.detail.logStyle.background' "rgb(22, 22, 24)"
      fi
    done
    # AC7, AC8, AC6: the rows the audit drew its defects from.
    if read_dom served Runs 0 4000 "&open=board-pick&filter=all&run=CDT-867"; then
      FRESHAGE=$(dq "[.ages[] | select(.run==\"$SUBRUN\") | .text] | first")
      if [ -n "$FRESHAGE" ] && [ "$FRESHAGE" != "0m" ] && [ "$FRESHAGE" != "null" ]; then
        row AC7 "the sub-minute run's age cell" "a non-zero age word" \
          "$FRESHAGE" PASS
      else
        row AC7 "the sub-minute run's age cell" "a non-zero age word" \
          "${FRESHAGE:-no cell for $SUBRUN}" FAIL
      fi
      # The title law, painted, as DRIVER-RULING-904-RENDER-1 (D4) re-cuts it:
      # the overlay titles the run ONCE. The heading carries the row's whole
      # subject, wrapped and unclipped (the wrap at 390 px is measured in
      # test-chief-run-detail.sh's narrow-frame rows), and the breadcrumb
      # names the run by key alone.
      DCH=$(dq '.detail.head.chars'); DCLIP=$(dq '.detail.head.clipped')
      DELIP=$(dq '.detail.head.ellip'); DLINES=$(dq '.detail.head.lines')
      NTIT=$(dq '.detail.titleNodes')
      # The row the overlay was opened from, read off the same painted page: the
      # heading's subject is that cell's text, character for character.
      RCH=$(dq '[.runs.rows[] | select((.key | gsub("^\\s+|\\s+$"; ""))
        == "CDT-867") | .subject.chars] | first // 0')
      PAINTED=$(printf '%s' "${DLINES:-0}" | awk '{print ($1 >= 1) ? 1 : 0}')
      if [ "${DCH:-0}" -gt 80 ] && [ "$DCLIP" = "false" ] \
        && [ "$DELIP" = "false" ] && [ "${DCH:-x}" = "${RCH:-y}" ] \
        && [ "$PAINTED" = "1" ] && [ "${NTIT:-x}" = "1" ]; then
        row AC9 "the overlay titles the run once, with the row's full subject" \
          "one painted title, the row title's length ($RCH chars), no ellipsis" \
          "$NTIT title(s), $DCH chars, $DLINES lines, clip=$DCLIP ellip=$DELIP" PASS
      else
        row AC9 "the overlay titles the run once, with the row's full subject" \
          "one painted title, the row title's length ($RCH chars), no ellipsis" \
          "${NTIT:-?} title(s), $DCH chars (row $RCH), $DLINES lines, clip=$DCLIP ellip=$DELIP" FAIL
      fi
      CKEY=$(dq '.detail.crumb.text'); CCLIP=$(dq '.detail.crumb.clipped')
      CELIP=$(dq '.detail.crumb.ellip')
      if [ "$CKEY" = "CDT-867" ] && [ "$CCLIP" = "false" ] && [ "$CELIP" = "false" ]; then
        row AC9 "the crumb names the run by its key alone" \
          "CDT-867, unclipped, no ellipsis" "$CKEY, clip=$CCLIP" PASS
      else
        row AC9 "the crumb names the run by its key alone" \
          "CDT-867, unclipped, no ellipsis" \
          "${CKEY:-no crumb}, clip=$CCLIP ellip=$CELIP" FAIL
      fi
      # DRIVER-RULING-904-REVIEW-1 (D7): the version rides beside Chief in the
      # rail header; the foot keeps the node and collapse control on one row.
      ROWH=$(dq '[.rail[] | select(.sel == ".rail-foot-row") | .h] | first')
      CTLH=$(dq '[.rail[] | select(.sel == "#sidebar-toggle") | .h] | first')
      ONEROW=$(awk -v r="${ROWH:-0}" -v c="${CTLH:-0}" \
        'BEGIN { print (r > 0 && c > 0 && r <= c + 1) ? 1 : 0 }')
      if [ "$ONEROW" = "1" ]; then
        row AC6 "the rail foot is one row, one control tall" \
          "the row's height is the collapse control's height" \
          "row ${ROWH}px, control ${CTLH}px" PASS
      else
        row AC6 "the rail foot is one row, one control tall" \
          "the row's height is the collapse control's height" \
          "row ${ROWH:-none}px, control ${CTLH:-none}px" FAIL
      fi
      row_served_version AC6 "the rail header names the served plugin version"
      for DEAD in "#rail-status" "#rail-node" "#timeline-count" "#needs-now-counts"; do
        DSHOWN=$(dq "[.rail[] | select(.sel == \"$DEAD\") | .shown] | first")
        equals AC6 "the retired foot seam $DEAD paints nothing" "false" "$DSHOWN"
      done
      CLIPS=$(dq '[.rail[] | select(.shown and .sel != "#sidebar-toggle" and .clipped) | .sel] | join(",")')
      if [ -z "$CLIPS" ] || [ "$CLIPS" = "" ]; then
        row AC6 "no footer line clips with an ellipsis at 1440 px" "no clipping" \
          "none clipped" PASS
      else
        row AC6 "no footer line clips with an ellipsis at 1440 px" "no clipping" \
          "$CLIPS" FAIL
      fi
      saysnt AC6 "a live rail paints no connecting word" \
        '[.rail[] | .text] | join(" | ")' "connecting"
    fi
    # AC3, the legacy source. Approved copy in MOCKUP_TEMPLATES is the mockup
    # itself; the audit covers the hand-written legacy renderers around it.
    LEGACY_APP="$IO/app.js"
    sed '/^const MOCKUP_TEMPLATES[[:space:]]*=/, $d' "$APP" > "$LEGACY_APP"
    for S in "Today is a digest: it names ships, decisions, and open" \
      "No runs list here — the rail's Runs page is the only list" \
      "Drives tickets to done, autopilot auto" \
      "Write the ruling the run records on its next stint" \
      "Steer the session at its next step"; do
      for F in "$INDEX" "$LEGACY_APP" "$CSS"; do
        hasnt AC3 "${F##*/} ships no audited sentence" "$F" "$S"
      done
    done
  fi
fi

# --- AC15: the render matrix -------------------------------------------------
section "AC15 — the live-snapshot render set, light and dark, bytes only"

# 10 screens × 2 themes × 3 widths, painted from this tree (after) and from the
# branch baseline (before). <name> <screen> <scenario> <open> <run> <query>
SHOTS="needs-empty Needs empty
needs-halt Needs served needs-pick CDT-867-r4
runs-list Runs served
runs-board Kanban served
runs-timeline Timeline served
run-overlay Detail served run-page CDT-867
run-ticket RunTicket served run-ticket
chat Chat served
today Today served
phone PhoneNeeds served"
WIDTHS="1440x900 1280x820 390x844"

# want_shot <name> — the shot filter: an empty filter admits every shot.
want_shot() {
  [ -z "$SCREEN_FILTER" ] && return 0
  case " $SCREEN_FILTER " in *" $1 "*) return 0 ;; esac
  return 1
}

if [ "$RENDERS" != "1" ]; then
  row AC15 "the render set" "10 screens x 2 themes x 3 widths, after + before" \
    "skipped (CHIEF_904_RENDERS=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC15 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" \
    "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC15 "the sanctioned renderer" "$IMAGE runs chromium" \
    "the pinned image is absent" FAIL
elif [ -z "$BASE" ]; then
  row AC15 "the render set" "the after set rides a baseline" \
    "no baseline — the lane fails closed (AC15)" FAIL
else
  for T in pngtopnm pnmcut pnmtopng pnmfile; do
    command -v "$T" >/dev/null 2>&1 || die "$T is absent — the crop is a netpbm pass"
  done
  # CDT-904 recovery r3 (D1): the shared render path proves its own teeth before
  # the matrix runs — a stale capture, a capture of the wrong frame, and a fresh
  # one. The phone rows of this set are the shape the defect produced.
  selftest_shots AC15
  ROK=1
  IO="$ROOT/.cache/docker-io/test-chief-live-data"
  # The baseline tree carries the commit in its name: a run at a new baseline
  # never reads the previous baseline's tree, and the prune below leaves only
  # the tree this run's commit names.
  BASE_TREE="$IO/baseline-$BASE"
  BASE_WEB=""
  mkdir -p "$IO" \
    && mkdir -p "$RENDER_DIR/after" "$RENDER_DIR/before" \
    && find "$IO" -mindepth 1 -maxdepth 1 -not -name "baseline-$BASE" \
         -exec rm -rf {} + \
    || { row AC15 "the lane stages into its I/O folder" "$IO is writable" \
      "cannot prepare $IO" FAIL; ROK=0; }
  if [ "$ROK" = "1" ] && [ "$BEFORE" = "1" ]; then
    # The baseline's own shipped product files, unpacked into the lane's fixed,
    # git-ignored container-I/O root. The harness — the reader, the boot, the
    # driver, the frames, the snapshot — is this tree's: the before set is the
    # baseline's page under today's harness, which is the comparison AC15 names.
    # Every PNG stays under $RENDER_DIR, never in the repo. The tree is built
    # whole in one pass (a half-unpacked tree would render a half-baseline), and
    # a failed build retires the before set rather than rendering it.
    BASE_WEB="$BASE_TREE/control-plane/cmd/chiefd/web"
    if ! { rm -rf "$BASE_TREE" && mkdir -p "$BASE_TREE" \
      && git -C "$ROOT" archive "$BASE" control-plane/cmd/chiefd/web \
           | tar -x -C "$BASE_TREE"; }; then
      row AC15 "the baseline tree unpacks" "$BASE ships the web tree" \
        "git archive failed" FAIL
      BEFORE=0; BASE_WEB=""
    elif [ ! -f "$BASE_WEB/index.html" ] || [ ! -f "$BASE_WEB/app.js" ] \
      || [ ! -f "$BASE_WEB/style.css" ]; then
      row AC15 "the baseline tree unpacks" "$BASE ships the web tree" \
        "the tree is incomplete" FAIL
      BEFORE=0; BASE_WEB=""
    fi
  fi
  if [ "$ROK" = "1" ]; then
    printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
    while IFS= read -r LINE || [ -n "$LINE" ]; do
      [ -n "$LINE" ] || continue
      set -- $LINE
      OUT=$1; SCR=$2; SCN=$3; OP=${4:-}; RUN=${5:-}
      want_shot "$OUT" || continue
      for SIZE in $WIDTHS; do
        FR=page; [ "$SIZE" = "390x844" ] && FR=phone
        render_one "$WEB" "$RENDER_DIR/after" "$OUT" "$SCR" "$FR" "$SIZE" "$OP" "$RUN" "$SCN"
        if [ "$BEFORE" = "1" ] && [ -n "$BASE_WEB" ]; then
          render_one "$BASE_WEB" "$RENDER_DIR/before" "$OUT" "$SCR" "$FR" "$SIZE" "$OP" "$RUN" "$SCN"
        fi
      done
    done <<SHOTS
$SHOTS
SHOTS
    # Each light/dark pair must differ: the theme reaches the paint. Every after
    # frame must differ from its before counterpart: the ticket moved the pixels.
    while IFS= read -r LINE || [ -n "$LINE" ]; do
      [ -n "$LINE" ] || continue
      set -- $LINE
      OUT=$1
      want_shot "$OUT" || continue
      for SIZE in $WIDTHS; do
        for D in after before; do
          if [ "$D" = before ] && [ "$BEFORE" != "1" ]; then
            continue
          fi
          L="$RENDER_DIR/$D/$OUT-light-$SIZE.png"
          MD="$RENDER_DIR/$D/$OUT-dark-$SIZE.png"
          if [ ! -f "$L" ] || [ ! -f "$MD" ]; then
            row AC15 "$OUT light differs from dark ($SIZE, $D)" \
              "two distinct paints" "a PNG is missing" FAIL
          elif [ "$(md5 "$L")" != "$(md5 "$MD")" ]; then
            row AC15 "$OUT light differs from dark ($SIZE, $D)" \
              "two distinct paints" \
              "$(md5 "$L" | cut -c1-8)/$(md5 "$MD" | cut -c1-8)" PASS
          else
            row AC15 "$OUT light differs from dark ($SIZE, $D)" \
              "two distinct paints" "identical md5" FAIL
          fi
        done
        [ "$BEFORE" = "1" ] || continue
        # AC15's pair law applies when the painted web tree moved. CDT-959's
        # served-recovery diff is the named non-visual exception; all other
        # after-set checks above remain unchanged.
        WEB_DIFF=$(painted_web_diff "$ROOT" "$BASE")
        for TH in light dark; do
          A="$RENDER_DIR/after/$OUT-$TH-$SIZE.png"
          B="$RENDER_DIR/before/$OUT-$TH-$SIZE.png"
          baseline_frame_row AC15 "$OUT ($TH, $SIZE) differs from the baseline" \
            "$A" "$B" "$WEB_DIFF" "$BASE" "$OUT"
        done
      done
    done <<SHOTS
$SHOTS
SHOTS
    if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
      row AC15 "no PNG lands in the repo" "the render dir only" \
        "a PNG is in git status" FAIL
    else
      row AC15 "no PNG lands in the repo" "the render dir only" \
        "$RENDER_DIR" PASS
    fi
    # The render-review halt's material (AC29): the paths and the md5s, printed
    # as bytes. The lane never opens a PNG.
    NPNG=$(find "$RENDER_DIR" -name '*.png' -type f | wc -l | tr -d ' ')
    printf '\nrender set: %s PNGs under %s — bytes only (file, size, IHDR, md5sum)\n' \
      "$NPNG" "$RENDER_DIR"
    find "$RENDER_DIR/after" -name '*.png' -type f | sort | while IFS= read -r P; do
      printf '  %-64s %s %s\n' "$P" "$(ihdr "$P")" "$(md5 "$P")"
    done
  fi
fi

# --- AC16: the scope guard ---------------------------------------------------
section "AC16 — the product diff stays inside the Chief and pixel-gate CI files"

if [ -z "$BASE" ]; then
  row AC16 "the scope check" "a baseline to diff against" "no baseline" FAIL
else
  # The sanctioned set is the web tree, the tests that pin it (its shell lanes,
  # its Go tests — web_test.go and the suite's page-landmark proof in
  # main_test.go, which reads the served page), the CDT-959 snapshot cursor
  # files, the suite that wires the lanes, the spec, and the smoke workflow
  # that runs the fixture pixel gate. CDT-960 adds its README, autopilot
  # ship-gate, and CI-test surfaces. CDT-962 adds the handshake diagnostics,
  # retry-ladder, and host-restart server files and their tests (SPEC-080).
  OUTSIDE=$(git -C "$ROOT" diff --name-only "$BASE" -- . \
    | grep -v -e '^control-plane/cmd/chiefd/web/' \
      -e '^control-plane/cmd/chiefd/web_test\.go$' \
      -e '^control-plane/cmd/chiefd/main_test\.go$' \
      -e '^control-plane/cmd/chiefd/web\.go$' \
      -e '^control-plane/chief/api\.go$' \
      -e '^control-plane/chief/boardcache\.go$' \
      -e '^control-plane/chief/chief\.go$' \
      -e '^control-plane/chief/cdt959_test\.go$' \
      -e '^control-plane/chief/stream_test\.go$' \
      -e '^control-plane/chief/output\.go$' \
      -e '^control-plane/chief/stream\.go$' \
      -e '^control-plane/chief/output_timestamp_test\.go$' \
      -e '^control-plane/test\.sh$' -e '^specs/' \
      -e '^\.github/workflows/smoke\.yml$' \
      -e '^README\.md$' \
      -e '^skills/autopilot/SKILL\.md$' \
      -e '^skills/autopilot/chief-e2e-gate\.sh$' \
      -e '^skills/autopilot/ship-gate-council\.md$' \
      -e '^skills/autopilot/ship-pipeline\.md$' \
      -e '^skills/autopilot/test\.sh$' \
      -e '^tools/ci-workflow-test\.sh$' \
      -e '^control-plane/agent/agent\.go$' \
      -e '^control-plane/agent/container\.go$' \
      -e '^control-plane/agent/runner\.go$' \
      -e '^control-plane/agent/shim\.go$' \
      -e '^control-plane/agent/cdt957_session_wait_test\.go$' \
      -e '^control-plane/agent/cdt962_handshake_diag_test\.go$' \
      -e '^control-plane/chief/actions\.go$' \
      -e '^control-plane/chief/actions_test\.go$' \
      -e '^control-plane/chief/correction_restart\.go$' \
      -e '^control-plane/chief/cdt860_recovery_test\.go$' \
      -e '^control-plane/chief/cdt860_runner_test\.go$' \
      -e '^control-plane/chief/cdt889_reload_test\.go$' \
      -e '^control-plane/chief/cdt918_premise_ladder_test\.go$' \
      -e '^control-plane/chief/cdt957_handshake_backoff_test\.go$' \
      -e '^control-plane/chief/cdt967_restart_exit_test\.go$' \
      -e '^control-plane/chief/cdt962_handshake_ladder_test\.go$' \
      -e '^control-plane/chief/cdt962_boot_restart_test\.go$' \
      -e '^control-plane/chief/takeover_test\.go$' \
      -e '^control-plane/chief/ladders\.go$' \
      -e '^control-plane/chief/recovery\.go$' \
      -e '^control-plane/journal/replay\.go$' \
      -e '^control-plane/journal/state\.go$' \
      -e '^control-plane/run/budget\.go$' \
      -e '^control-plane/run/machine\.go$' \
      -e '^control-plane/run/raw\.go$' \
    | grep -v '^$' || true)
  if [ -z "$OUTSIDE" ]; then
    row AC16 "every changed path is in the Chief or pixel-gate CI scope" \
      "Chief web/tests/spec + .github/workflows/smoke.yml" "all paths in scope" PASS
  else
    row AC16 "every changed path is in the Chief or pixel-gate CI scope" \
      "Chief web/tests/spec + .github/workflows/smoke.yml" \
      "$(printf '%s' "$OUTSIDE" | tr '\n' ' ' | cut -c1-60)" FAIL
  fi
  # The timestamp and snapshot cursor API seams are intentional exceptions;
  # every other server path stays inside this row.
  SERVER=$(git -C "$ROOT" diff --name-only "$BASE" -- control-plane/chief \
    control-plane/agent control-plane/run control-plane/journal \
    control-plane/hostadapter 'control-plane/cmd/chiefd/*.go' \
    | grep -v -e '_test\.go$' \
      -e '^control-plane/chief/api\.go$' \
      -e '^control-plane/chief/boardcache\.go$' \
      -e '^control-plane/chief/chief\.go$' \
      -e '^control-plane/chief/output\.go$' \
      -e '^control-plane/cmd/chiefd/web\.go$' \
      -e '^control-plane/chief/stream\.go$' \
      -e '^control-plane/agent/agent\.go$' \
      -e '^control-plane/agent/container\.go$' \
      -e '^control-plane/agent/runner\.go$' \
      -e '^control-plane/agent/shim\.go$' \
      -e '^control-plane/chief/actions\.go$' \
      -e '^control-plane/chief/correction_restart\.go$' \
      -e '^control-plane/chief/ladders\.go$' \
      -e '^control-plane/chief/recovery\.go$' \
      -e '^control-plane/journal/replay\.go$' \
      -e '^control-plane/journal/state\.go$' \
      -e '^control-plane/run/budget\.go$' \
      -e '^control-plane/run/machine\.go$' \
      -e '^control-plane/run/raw\.go$' || true)
  if [ -z "$SERVER" ]; then
    row AC16 "no unrelated server file changed" "only the timestamp and snapshot cursor seams" "untouched" PASS
  else
    row AC16 "no unrelated server file changed" "only the timestamp and snapshot cursor seams" \
      "$(printf '%s' "$SERVER" | tr '\n' ' ' | cut -c1-60)" FAIL
  fi
  # The favicon embed and route are intentional; any added or removed /v1
  # route fails even though web.go is in the sanctioned server scope.
  NEW_V1=$(git -C "$ROOT" diff "$BASE" -- "$GO_WEB" |
    grep -E '^[+-][^+].*HandleFunc\([[:space:]]*"(GET|POST) /v1' || true)
  if [ -z "$NEW_V1" ]; then
    row AC16 "no new /v1 route is added" "no added /v1 route" "favicon/embed only" PASS
  else
    row AC16 "no new /v1 route is added" "no added /v1 route" "$NEW_V1" FAIL
  fi
  NREAD=$(git -C "$ROOT" diff "$BASE" -- control-plane/cmd/chiefd/web/app.js \
    | grep -c '^+.*fetch(`\?"/v1/' || true)
  if [ "${NREAD:-0}" -le 0 ]; then
    row AC16 "the page reads no route the server does not serve" \
      "no added /v1 fetch literal" "${NREAD:-0} added" PASS
  else
    row AC16 "the page reads no route the server does not serve" \
      "no added /v1 fetch literal" "$NREAD added" FAIL
  fi
fi

# DRIVER-RULING-904-LOOP-1: the mechanical mockup-pixel gate rides the live
# render lane, but stays independent of its live-data rows and snapshot.
if [ "$RENDERS" = "1" ] && [ "${CHIEF_904_PIXELS:-1}" = "1" ]; then
  if bash "$CONF/check-mockup-pixels.sh"; then
    row AC15 "the mockup fixture pixel gate" "every view <= 2%" "pass" PASS
  else
    row AC15 "the mockup fixture pixel gate" "every view <= 2%" "failed" FAIL
  fi
fi

printf '\nchief-live-data: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-live-data: PASS — the live shapes render clean (AC2, AC3, AC7, AC8, AC11, AC15, AC16)"
