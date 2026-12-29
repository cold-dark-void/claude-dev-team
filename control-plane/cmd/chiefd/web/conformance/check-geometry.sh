#!/usr/bin/env bash
# CDT-763-C2 — the geometry lane: the sidebar rail must not clip, cover, or
# scroll the page sideways (CDT-763 ACs reflow and kanban-visible).
#
# One staged live page per screen (stage.sh live), one pinned-container run
# per viewport, measuring BOTH rail states in one load: the driver
# (geometry.js) measures the expanded rail, clicks the page's own
# #sidebar-toggle, and measures the collapsed rail. Rows land in one
# <pre id="conf-geometry">; every row must PASS and the lane exits 1 on any
# FAIL. Screens: the eight desktop stage screens (Runs Needs Detail Today
# Kanban Timeline Chat — the last three as modes of the one Runs page) at
# 1280x820 and 1024x768 in both
# rail states, plus the phone at 390x844 — the rail absent, the run verbs
# inside the viewport, and the phone's true 390 px frame (frame390.html) for
# the phone and for the desktop-mapped views (CDT-763-F3 N3: Needs Detail
# Timeline), where the page's only law is that it never scrolls
# sideways. RunTicket stays out: its backdrop overlay covers the viewport by
# design, and Detail since CDT-870 AC1 made the run detail that same shape. NO reference comparison — the retargeted lane (T10)
# measures the live rail's own pinned rows, re-derived from a measured run
# of the chief-linear rail.
#
# The pinned image, the run flags, and the fail-closed image check are
# check.sh's own (M4/M9/AC7): --rm, no fixed container name, no network, the
# same --virtual-time-budget the measurement writes wait on.
#
# Container I/O (SPEC-049 M1/M2, CDT-785): the lane stages into the fixed,
# reused folder .cache/docker-io/check-geometry at the repo root and mounts
# that root ONCE per container run (-v "$IO:/work:ro"), navigating the page
# below /work. The mounted host path is run-stable, so Docker Desktop's
# bind-mount registry gains no entry per run; per-screen staging lands in
# stable subdirectories the lane clears at the start of each run.
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
IMAGE=chief-conformance:cdt-714
# The sanctioned container client (the Chief render lanes' rule, CDT-867 AC8):
# DOCKER_BIN names it; the default is the host's docker on PATH and, on a host
# without one, the sanctioned /home/devteam/bin/docker. DOCKER_HOST is inherited
# as every Chief lane inherits it — on this host the socket is
# unix:///run/user/2000/docker.sock; the smoke job's ubuntu-latest runner has
# docker on PATH and its own default socket, so the lane overrides nothing.
DOCKER_BIN=${DOCKER_BIN:-$(command -v docker 2>/dev/null || printf '%s' /home/devteam/bin/docker)}

# The fixed I/O root needs the repo. Fail closed when the checkout is absent —
# every caller of this lane runs inside one. Resolve from $HERE, not the cwd,
# so the lane works from any directory (the stream lanes' form).
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "FAIL: the geometry lane needs the repo root for its fixed container-I/O folder (SPEC-049 M1)" >&2
  exit 1
fi
IO="$ROOT/.cache/docker-io/check-geometry"
# CDT-870 AC1 retires the run detail's own view: it is the overlay over the Runs
# page, and a full-width scrim covers the viewport by design — the shape that
# already keeps RunTicket out. Detail's two page laws (the 64 px clock cell that
# never wraps, the steer field's system 13px type) ride the overlay now and are
# measured there, in web/test-chief-run-detail.sh's measured block; the rail laws
# belong to the Runs page and stay in this lane on the Runs screen. The phone
# frame keeps Detail below: its rows measure page-level overflow, which the
# overlay answers inside 390 px.
GEOM_SCREENS=${GEOM_SCREENS:-"Runs Needs Today Kanban Timeline Chat"}
# The desktop-mapped views the 390 px frame measures for page-level overflow
# (CDT-763-F3 N3): the views whose artboard draws a fixed side pane — the needs
# inbox, the console det, the detail pane, the timeline's label column.
GEOM_390_SCREENS=${GEOM_390_SCREENS:-"Needs Detail Timeline"}
# CDT-890 AC3 (SCOPE-Q-6): the design-system matrix. The four pages the ticket
# names, in light and dark, at the true 1440x900 frame and the 1280x820 frame.
DS_SCREENS=${DS_SCREENS:-"Runs Needs Chat Today"}
DS_THEMES=${DS_THEMES:-"light dark"}
# CDT-890 AC5: the computed-DOM token audit's screen set — every page and
# panel AC5 names, at the 1440 frame, plus the phone's own screens at 390 px
# (the frame390.html run, where the page reads innerWidth 390). The audit
# reads the built DOM's computed values; it rides its own staged flag
# (CHIEF_STAGE_AUDIT) so the overlay pages answer the audit without owing the
# AC3 matrix's head/toolbar geometry.
DS5_SCREENS=${DS5_SCREENS:-"Runs Kanban Timeline Detail RunTicket Needs Chat Today"}
DS5_390_SCREENS=${DS5_390_SCREENS:-"Phone PhoneNeeds PhoneDetail"}
# CDT-904 AC4/AC5: the two width laws' own matrix. Every top-level page (Runs in
# its three modes, Needs you, Chat, Today) owes `ds-page-header-width`, and the
# run-detail overlay owes `ds-detail-overlay-width`; both run in light and dark
# at the true 1440x900 and 1280x820 frames, plus the phone's 390 px frame. The
# matrix answers only those two tokens — the overlay covers the viewport by
# design, so the AC3 head/toolbar laws stay on the pages that own them.
DSW_SCREENS=${DSW_SCREENS:-"Runs Kanban Timeline Needs Chat Today Detail"}
# CDT-904 recovery r3 (D1): the 390 px matrix covers every screen the render set
# names — the four Runs views, Needs you, Run a ticket, Chat, Today, the run
# overlay, and the two phone compositions — in light and dark. Each owes the
# phone's frame law, so a screen that keeps a desktop rail (or insets its content
# behind one) at 390 px is named by name.
DSW_390_SCREENS=${DSW_390_SCREENS:-"Runs Kanban Timeline Needs RunTicket Chat Today Detail Phone PhoneNeeds"}
# The width laws and the panel each screen owes them: the header law is every
# page's, the overlay law the run detail's, and the rail-collapse law every
# screen at every width (DRIVER-RULING-904-RENDER-1 D1). A named law that emits
# no row on the screen that owns it fails closed. The second argument is the
# frame label: the phone frame adds its own content-start law (CDT-904 recovery
# r3, D1), and the dialog screens owe no header law in any frame.
dsw_tokens() { # screen label
  local base
  case "$1" in
    Detail) base="ds-page-header-width ds-detail-overlay-width ds-rail-collapse-640" ;;
    PhoneDetail) base="ds-detail-overlay-width ds-rail-collapse-640" ;;
    RunTicket) base="ds-rail-collapse-640" ;;
    *) base="ds-page-header-width ds-rail-collapse-640" ;;
  esac
  case "$2" in
    390-frame) base="$base ds-phone-content-start" ;;
  esac
  # CDT-904 AC7 (rework R6): the runs list owes its labelled columns at the
  # phone's frame too — the list screen, and the page the overlay opens over it.
  case "$1/$2" in
    Runs/390-frame|Detail/390-frame) base="$base ds-phone-runs-list-columns" ;;
  esac
  printf '%s\n' "$base"
}
# The panels AC5 names, per screen — the audit fails closed when a named
# panel emits no row, so a screen that stopped rendering its panel is a FAIL
# and not a quiet pass.
ds5_panels() {
  case "$1" in
    Runs) echo "rail head list foot" ;;
    Kanban) echo "rail head board foot" ;;
    Timeline) echo "rail head timeline foot" ;;
    Detail) echo "rail detail" ;;
    RunTicket) echo "rail run-ticket" ;;
    Needs) echo "rail head inbox foot" ;;
    Chat) echo "rail head chat foot" ;;
    Today) echo "rail head digest foot" ;;
    Phone) echo "rail head digest" ;;
    PhoneNeeds) echo "rail head inbox" ;;
    # CDT-890 AC5 rework: the phone's Detail screen IS the run-detail sheet
    # (measure.js drives the Runs list with openDetail), so the panel the audit
    # names there is the sheet — the triage set measured the page the screen
    # does not name.
    PhoneDetail) echo "detail" ;;
    *) echo "" ;;
  esac
}
# Every design-system law geometry.js emits; the self-test proves each one fires.
# CDT-904 R5 retired the Runs toolbar row (ds-toolbar-row-centre left with the
# markup) and the runs-list grid gained its labelled-column law.
DS_TOKENS="ds-header-48-brand-48 ds-head-row-centre \
ds-controls-are-28px ds-segments-are-24px ds-shared-x ds-no-cut-label \
ds-list-row-36px ds-list-row-centre ds-list-row-baseline \
ds-inbox-row-rides-the-36px-floor ds-page-header-width ds-detail-overlay-width \
ds-runs-list-columns"
# The AC5 audit laws the synthetic phone page must break — the phone's own
# fail-closed proof (CDT-890 AC5 rework). CDT-904 recovery r3 (D1) adds the
# phone's frame law: the same page that keeps a fixed 224 px rail must fail the
# content-start law too.
DS5_PHONE_TOKENS="ds-tok-detail-colour ds-tok-detail-space ds-phone-content-start"
# CDT-904 AC7 (rework R6): the phone's own runs-list law. Its synthetic page
# folds the labelled column row away — the defect AC7 names at 390 px — and the
# self-test proves the law fires on it.
DS_PHONE_RUNS_TOKENS="ds-phone-runs-list-columns"
# chromium 156 reserves this much window chrome inside --window-size (measured),
# so a frame that lays the page out at WxH runs at --window-size=W,(H+CHROME_PX).
CHROME_PX=143

# The row format (QA r3 F7): every row names its screen, so a FAIL is
# attributable — screen state token expected actual verdict.
ROWFMT='%-10s %-9s %-26s %-30s %-30s %s\n'

FAILS=0

row() { # screen state token expected actual pass
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5" "$6"
  if [ "$6" = "FAIL" ]; then FAILS=$((FAILS + 1)); fi
}

emit_rows() { # screen json-file — one row per driver row
  local s="$1" f="$2"
  while IFS=$'\t' read -r scr state token expected actual verdict || [ -n "$scr" ]; do
    row "${scr:-$s}" "$state" "$token" "$expected" "$actual" "$verdict"
  done < <(jq -r '.rows[] | [.screen, .state, .token, .expected, .actual, .verdict] | @tsv' "$f")
}

# dump_geometry: the one pinned invocation of SPEC-048 M4 (the mount-source
# clause amended by CDT-785) with the SPEC-049 M2 mount shape — the fixed I/O
# root is the only mount source, and the page sits below /work at its stable
# staging subdirectory. Every screen shape (the plain page, the 390 px frame,
# the design-system frames, the synthetic self-test page) runs and extracts
# through here; each caller owns its rows (CDT-890 rework: Copy-extract,
# SPEC-003). Sets G_JSON (the geometry JSON path), G_ERR (the harness-fault
# text, empty when clean), and G_WHY (why a failed run failed).
G_JSON=""
G_ERR=""
G_WHY=""
dump_geometry() { # staging subdir, page under /work, window WxH, time budget
  local sub="$1" page="$2" win="$3" budget="$4" out json
  G_JSON=""
  G_ERR=""
  G_WHY=""
  out="$WORK/$sub.dump"
  if ! "$DOCKER_BIN" run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
      -e HOME=/tmp -v "$IO:/work:ro" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files \
      --user-data-dir=/tmp/p --window-size="$win" --virtual-time-budget="$budget" \
      --dump-dom "file:///work/$sub/$page" >"$out" 2>"$out.stderr"; then
    G_WHY="the run failed: $(head -2 "$out.stderr" | tr '\n' ' ')"
    return 1
  fi
  json="$WORK/$sub.json"
  sed -n 's/.*<pre id="conf-geometry">\([^<]*\)<\/pre>.*/\1/p' "$out" | head -1 >"$json"
  # A frame that copied nothing leaves its own channel at "pending": the page
  # inside never measured, which is the same fault as an absent channel.
  if [ ! -s "$json" ] || [ "$(tr -d ' \t\n' <"$json")" = "pending" ]; then
    G_WHY="absent from the dump — the page never measured"
    return 1
  fi
  G_JSON="$json"
  G_ERR=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$out" | head -1)
  return 0
}

# stage_geometry: stage the live side and append the driver after measure.js,
# the way stage.sh appends the measurement driver — the check owns its own
# stage step, stage.sh stays untouched.
stage_geometry() { # screen dest-dir — prints the staged tree
  local d
  d=$(bash "$HERE/stage.sh" live "$1" "$2")
  cp "$HERE/geometry.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  printf '%s\n' "$d"
}

# AC7: fail closed, naming the image, before any row output.
if ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "FAIL: chief-conformance:cdt-714 image is absent — the geometry lane cannot run (AC7)" >&2
  exit 1
fi

# SPEC-049 M4: the pre-flight probe runs before this lane's first container
# run. A dead daemon halts here with the docker error text, the operator
# action, and (inside an autopilot run) one halt card.
bash "$HERE/probe-docker.sh"

WORK=$IO
mkdir -p "$WORK"
# SPEC-049 M2: clear the fixed folder's contents at the start of every run.
# The folder itself is never deleted, so the mounted host path never moves.
if ! find "$WORK" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
  echo "FAIL: the geometry lane cannot clear its fixed I/O folder: $WORK (SPEC-049 M2)" >&2
  exit 1
fi

echo "geometry (CDT-763-C2): the rail must not clip, cover, or scroll sideways"
printf "$ROWFMT" screen state token expected actual result

# One measured run per screen and viewport; both rail states ride it.
# Staging lands in the stable subdirectory "$WORK/$s-$label" (SPEC-049 M2 —
# the same path every run, overwritten); the mount stays the fixed root.
run_screen() { # screen win(w,h) label
  local s="$1" wh="$2" label="$3" sub d
  sub="$s-$label"
  d=$(stage_geometry "$s" "$WORK/$sub") || return 0
  if ! dump_geometry "$sub" index.html "$wh" 500; then
    row "$s" "$label" "container-run" "exit 0 ($label)" "$G_WHY" "FAIL"
    return 0
  fi
  if [ -n "$G_ERR" ]; then
    row "$s" "$label" "harness-fault" "no fault ($label)" "$G_ERR" "FAIL"
    return 0
  fi
  emit_rows "$s" "$G_JSON"
}

# run_screen_390: the phone's true 390 px viewport (CDT-763-F1, ruling T2).
# --window-size=390,844 on the dump path clamps (measured: innerWidth 500,
# innerHeight 701, clientWidth 485), so the 390 measurement rides frame390.html
# — an iframe of exactly 390 px whose page runs the same geometry driver, whose
# channel this page copies into its own dump. The 390 rows emit at innerWidth 390
# alone (geometry.js); the lane fails closed when the frame reports no such row.
#
# CDT-763-F3 (QA P2, N3): the frame runs the desktop-mapped views as well
# ($GEOM_390_SCREENS). A view the page maps into the phone frame owes the
# phone's own law — the page never scrolls sideways — and before this the
# desktop screens were never measured there, so a fixed desktop column in the
# needs inbox and the console det shipped past the frame.
run_screen_390() { # screen label
  local s="$1" label="$2" sub d rows token
  sub="$s-$label"
  d=$(bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || return 0
  cp "$HERE/geometry.js" "$HERE/frame390.html" "$HERE/frame-copy.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  if ! dump_geometry "$sub" frame390.html "1280,900" 3000; then
    row "$s" "$label" "container-run" "exit 0 ($label)" \
      "$G_WHY — the 390 px frame never measured" "FAIL"
    return 0
  fi
  if [ -n "$G_ERR" ]; then
    row "$s" "$label" "harness-fault" "no fault ($label)" "$G_ERR" "FAIL"
    return 0
  fi
  emit_rows "$s" "$G_JSON"
  # Fail closed: a frame that measured at any other width carries no 390 rows.
  rows=$(jq -r '[.rows[] | select(.token == "phone-h-scroll-390")] | length' "$G_JSON")
  if [ "$rows" = "0" ]; then
    row "$s" "$label" "phone-h-scroll-390" \
      "the row emits at innerWidth 390" "the frame measured no 390 px viewport" "FAIL"
  fi
  # CDT-763-F3, kept by CDT-872 AC5: the phone's own .mobile-only boxes — the
  # Needs-you running strip and the full-width Run a ticket bar — are the phone
  # frame's rows. The clamped 500 px window folds every one of them, so they have
  # no box to measure there. They are the phone screen's own boxes, so only that
  # screen answers for them.
  if [ "$s" = "Phone" ]; then
    for token in phone-needs-strip-state-icon phone-needs-bar-is-the-artboards-go; do
      rows=$(jq -r --arg t "$token" \
        '[.rows[] | select(.token == $t)] | length' "$G_JSON")
      if [ "$rows" = "0" ]; then
        row "$s" "$label" "$token" \
          "the row emits at innerWidth 390" "the frame measured no 390 px viewport" "FAIL"
      fi
    done
  fi
}

# run_screen_ds: the CDT-890 design-system matrix (AC3, SCOPE-Q-6). One staged
# live page per screen and theme, measured through a true-size desktop frame:
# the 1440x900 frame runs at --window-size=1440,1043 and the 1280x820 frame at
# 1280,963 (chromium reserves 143 px of window chrome inside --window-size, so
# a direct window never lays out at the frame's size). The staged page carries
# the theme seed (stage.sh's CHIEF_STAGE_THEME) and the ds flag
# (CHIEF_STAGE_DS), which is what geometry.js emits its ds-* rows on.
run_screen_ds() { # screen theme frame-w frame-h label
  local s="$1" theme="$2" fw="$3" fh="$4" label="$5" sub d win rows
  sub="$s-$label-$theme"
  d=$(CHIEF_STAGE_THEME="$theme" CHIEF_STAGE_DS=1 \
    bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || return 0
  cp "$HERE/geometry.js" "$HERE/frame-ds.html" "$HERE/frame-copy.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  win="$fw,$((fh + CHROME_PX))"
  if ! dump_geometry "$sub" "frame-ds.html?w=$fw&h=$fh" "$win" 3000; then
    row "$s" "$label-$theme" "container-run" "exit 0 ($label $theme)" \
      "$G_WHY — the $label frame never measured" "FAIL"
    return 0
  fi
  if [ -n "$G_ERR" ]; then
    row "$s" "$label-$theme" "harness-fault" "no fault ($label $theme)" "$G_ERR" "FAIL"
    return 0
  fi
  emit_rows "$s" "$G_JSON"
  # Fail closed: a frame that emitted no design-system row measured nothing.
  rows=$(jq -r '[.rows[] | select(.token | startswith("ds-"))] | length' "$G_JSON")
  if [ "${rows:-0}" = "0" ]; then
    row "$s" "$label-$theme" "ds-rows" \
      "the design-system rows emit in the $label frame" \
      "the frame measured no ds-* row" "FAIL"
  fi
}

# run_screen_width: the CDT-904 AC4/AC5 width matrix. One staged live page per
# screen, theme, and desktop frame (the frame-ds.html shape run_screen_ds uses),
# and the lane emits only the two width-law rows the screen owns. Every named law
# must answer with a row: a screen that stopped painting its header, or an
# overlay that stopped opening, fails closed on the missing row.
run_screen_width() { # screen theme frame-w frame-h label
  local s="$1" theme="$2" fw="$3" fh="$4" label="$5" sub d win rows t
  sub="width-$s-$label-$theme"
  d=$(CHIEF_STAGE_THEME="$theme" CHIEF_STAGE_DS=1 \
    bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || return 0
  cp "$HERE/geometry.js" "$HERE/frame-ds.html" "$HERE/frame-copy.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  win="$fw,$((fh + CHROME_PX))"
  if ! dump_geometry "$sub" "frame-ds.html?w=$fw&h=$fh" "$win" 3000; then
    row "width-$s" "$label-$theme" "container-run" "exit 0 ($label $theme)" \
      "$G_WHY — the $label frame never measured" "FAIL"
    return 0
  fi
  if [ -n "$G_ERR" ]; then
    row "width-$s" "$label-$theme" "harness-fault" "no fault ($label $theme)" \
      "$G_ERR" "FAIL"
    return 0
  fi
  jq '{rows: [.rows[] | select(.token == "ds-page-header-width"
        or .token == "ds-detail-overlay-width"
        or .token == "ds-rail-collapse-640"
        or .token == "ds-phone-content-start")]}' "$G_JSON" \
    >"$WORK/$sub.width"
  emit_rows "width-$s" "$WORK/$sub.width"
  for t in $(dsw_tokens "$s" "$label"); do
    rows=$(jq -r --arg t "$t" '[.rows[] | select(.token == $t)] | length' "$G_JSON")
    if [ "${rows:-0}" = "0" ]; then
      row "width-$s" "$label-$theme" "$t" \
        "the law answers for the screen that owns it" "no $t row" "FAIL"
    fi
  done
}

# run_screen_width_390: the same two laws at the phone's true 390 px frame
# (frame390.html — chromium clamps a direct 390 px window). The overlay is the
# phone's bottom sheet there, so it owes the sheet's own width law.
run_screen_width_390() { # screen theme label
  local s="$1" theme="$2" label="$3" sub d rows t
  sub="width390-$s-$theme"
  d=$(CHIEF_STAGE_THEME="$theme" CHIEF_STAGE_DS=1 \
    bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || return 0
  cp "$HERE/geometry.js" "$HERE/frame390.html" "$HERE/frame-copy.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  if ! dump_geometry "$sub" frame390.html "1280,900" 3000; then
    row "width390-$s" "$label-$theme" "container-run" \
      "exit 0 ($label $theme)" "$G_WHY — the 390 px frame never measured" "FAIL"
    return 0
  fi
  if [ -n "$G_ERR" ]; then
    row "width390-$s" "$label-$theme" "harness-fault" \
      "no fault ($label $theme)" "$G_ERR" "FAIL"
    return 0
  fi
  jq '{rows: [.rows[] | select(.token == "ds-page-header-width"
        or .token == "ds-detail-overlay-width"
        or .token == "ds-rail-collapse-640"
        or .token == "ds-phone-content-start"
        or .token == "ds-phone-runs-list-columns")]}' "$G_JSON" \
    >"$WORK/$sub.width"
  emit_rows "width390-$s" "$WORK/$sub.width"
  for t in $(dsw_tokens "$s" "$label"); do
    rows=$(jq -r --arg t "$t" '[.rows[] | select(.token == $t)] | length' "$G_JSON")
    if [ "${rows:-0}" = "0" ]; then
      row "width390-$s" "$label-$theme" "$t" \
        "the law answers at innerWidth 390" "no $t row" "FAIL"
    fi
  done
}

# run_screen_audit: the CDT-890 AC5 computed-DOM token audit. One staged live# page per screen (theme seed light, CHIEF_STAGE_AUDIT=1), measured through the
# parameterized desktop frame at 1440x900, or through frame390.html for the
# phone set. geometry.js walks every named panel's visible boxes and answers
# four laws per panel (colour, type, radius, space) with the theme's own token
# values; the lane adds one fail-closed row per panel AC5 names for the screen.
run_screen_audit() { # screen label frame-w frame-h win page
  local s="$1" label="$2" fw="$3" fh="$4" win="$5" page="$6" sub d p rows
  sub="audit-$s-$label"
  d=$(CHIEF_STAGE_THEME=light CHIEF_STAGE_AUDIT=1 \
    bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || {
      row "audit-$s" "$label" "container-run" "the page stages" \
        "stage.sh failed — the audit ran no page" "FAIL"; return 0; }
  cp "$HERE/geometry.js" "$HERE/frame-ds.html" "$HERE/frame390.html" \
    "$HERE/frame-copy.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  if ! dump_geometry "$sub" "$page" "$win" 3000; then
    row "audit-$s" "$label" "container-run" "exit 0 ($label)" \
      "$G_WHY — the audit frame never measured" "FAIL"
    return 0
  fi
  if [ -n "$G_ERR" ]; then
    row "audit-$s" "$label" "harness-fault" "no fault ($label)" "$G_ERR" "FAIL"
    return 0
  fi
  # The audit frame runs the whole driver; only its own rows are the AC5
  # answer. The rail, overlap, and phone rows belong to the screens the
  # desktop matrix measures — an overlay page (Detail, RunTicket) covers the
  # viewport by design, which is why the rail matrix keeps them out.
  jq '{rows: [.rows[] | select(.token | startswith("ds-tok-"))]}' \
    "$G_JSON" >"$WORK/$sub.audit"
  emit_rows "audit-$s" "$WORK/$sub.audit"
  for p in $(ds5_panels "$s"); do
    rows=$(jq -r --arg t "ds-tok-$p-colour" \
      '[.rows[] | select(.token == $t)] | length' "$G_JSON")
    if [ "${rows:-0}" = "0" ]; then
      row "audit-$s" "$label" "ds-tok-$p" \
        "the named panel $p emits its audit rows" "no ds-tok-$p-* row" "FAIL"
    fi
  done
}

# selftest_page <sub> <screen> <theme> <page> <win> <css> — stage one synthetic
# violating page, splice the style block into its own head, and measure it. Both
# law sets ride every synthetic page (CHIEF_STAGE_DS + CHIEF_STAGE_AUDIT), so the
# AC3 matrix laws and the AC5 audit laws answer from one staging shape.
selftest_page() {
  local sub="$1" s="$2" theme="$3" page="$4" win="$5" css="$6" d
  d=$(CHIEF_STAGE_THEME="$theme" CHIEF_STAGE_DS=1 CHIEF_STAGE_AUDIT=1 \
    bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || return 1
  cp "$HERE/geometry.js" "$HERE/frame-ds.html" "$HERE/frame390.html" \
    "$HERE/frame-copy.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    -e "s#</head>#<style>/* CDT-890 synthetic violations */$css</style></head>#" \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  dump_geometry "$sub" "$page" "$win" 3000
}

# selftest_law <label> <json-file> <token> — the law fires with a FAIL row, or
# the self-test says it has no teeth.
selftest_law() { # label json token
  local label="$1" json="$2" t="$3"
  if [ "$(jq -r --arg t "$t" \
      '[.rows[] | select(.token == $t and .verdict == "FAIL")] | length' "$json")" = "0" ]; then
    echo "selftest: FAIL — $t stayed green on the $label page"
    return 1
  fi
  echo "selftest: PASS — $t fires on the $label page"
  return 0
}

# selftest_geometry: AC3's and AC5's self-test. Three synthetic violating pages —
# the Runs page (the header, toolbar, control, shared-x, label, and list-row
# laws), the Needs-you inbox (the inbox row's 36 px floor is the inbox's own law,
# and no Runs page carries an inbox row to break it), and the phone's run-detail
# sheet at the true 390 px frame (the computed-DOM audit's fail-closed proof) —
# must answer with a FAIL row for every named law. A law that stays green on the
# violating page has no teeth, and the lane says so.
selftest_geometry() {
  local missing=0 fired=0 rows
  rows="$WORK/selftest-rows.json"
  if ! selftest_page st-runs Runs dark "frame-ds.html?w=1440&h=900" \
      "1440,$((900 + CHROME_PX))" \
      'main > header{height:60px !important;align-items:flex-start !important}\
aside .ws{height:40px !important}\
main > header .b{height:34px !important}\
main > header .modes > *{height:30px !important}\
main > header{padding-left:64px !important}\
main > header h1{width:1px !important;overflow:hidden !important;white-space:nowrap !important}\
main > header .acts .b.g{margin-top:8px !important}\
.list .row{height:44px !important;align-items:flex-start !important}\
.list .row .ti{padding-top:6px !important}\
.list .row .ph{display:none !important}'; then
    echo "selftest: the Runs page: $G_WHY" >&2
    return 1
  fi
  cp "$G_JSON" "$WORK/selftest-runs.json"
  if ! selftest_page st-needs Needs light "frame-ds.html?w=1440&h=900" \
      "1440,$((900 + CHROME_PX))" \
      '.inbox .it{height:20px !important;min-height:20px !important;overflow:hidden !important}'; then
    echo "selftest: the Needs page: $G_WHY" >&2
    return 1
  fi
  cp "$G_JSON" "$WORK/selftest-needs.json"
  # CDT-904 AC4/AC5: the two width laws fire on a synthetic violating page — a
  # header that owns 60 % of the content box and a centred 900 px dialog
  # (the shape the ticket names as the defect) over a Runs page. The Detail
  # screen opens the overlay through the page's own seam, so the overlay law
  # has a box to measure.
  if ! selftest_page st-detail Detail dark "frame-ds.html?w=1440&h=900" \
      "1440,$((900 + CHROME_PX))" \
      'main > header{width:60% !important}\
.card2{left:10% !important;right:auto !important;\
transform:none !important;top:96px !important}'; then
    echo "selftest: the Detail page: $G_WHY" >&2
    return 1
  fi
  cp "$G_JSON" "$WORK/selftest-detail.json"
  jq -s '{rows: ([.[].rows[]])}' "$WORK/selftest-runs.json" \
    "$WORK/selftest-needs.json" "$WORK/selftest-detail.json" >"$rows"
  # DRIVER-RULING-904-RENDER-1 (D1): the phone page that keeps its fixed
  # 224 px rail is the violation the collapse law must catch.
  if ! selftest_page st-phone PhoneDetail light "frame390.html" "1280,900" \
      '.sheet{padding:7.5px !important;background:rgb(1,2,3) !important;margin-left:224px !important}\
body[data-screen="mobile"] .ph-h{display:flex !important;position:fixed\
!important;left:0;top:0;width:224px !important;height:100% !important}\
body[data-screen="mobile"] .card{margin-left:224px !important}'; then
    echo "selftest: the phone page: $G_WHY" >&2
    return 1
  fi
  cp "$G_JSON" "$WORK/selftest-phone.json"
  # CDT-904 AC7 (rework R6): the phone's own runs-list law. The synthetic page
  # folds the labelled column row away — the defect AC7 names at 390 px — and
  # the law must say so.
  if ! selftest_page st-phone-runs Runs light "frame390.html" "1280,900" \
      'body[data-screen="mobile"] .card .ti{display:none !important}'; then
    echo "selftest: the phone runs list: $G_WHY" >&2
    return 1
  fi
  cp "$G_JSON" "$WORK/selftest-phone-runs.json"
  for t in $DS_TOKENS; do
    if selftest_law "synthetic violating" "$rows" "$t"; then
      fired=$((fired + 1))
    else
      missing=$((missing + 1))
    fi
  done
  for t in $DS5_PHONE_TOKENS; do
    if selftest_law "synthetic phone" "$WORK/selftest-phone.json" "$t"; then
      fired=$((fired + 1))
    else
      missing=$((missing + 1))
    fi
  done
  for t in $DS_PHONE_RUNS_TOKENS; do
    if selftest_law "synthetic phone runs list" \
        "$WORK/selftest-phone-runs.json" "$t"; then
      fired=$((fired + 1))
    else
      missing=$((missing + 1))
    fi
  done
  [ "$missing" -eq 0 ] || { echo "selftest: $missing silent law(s)" >&2; return 1; }
  echo "selftest: PASS — all $fired design-system laws fire on a violating page"
  return 0
}

if [ "${1:-}" = "--selftest" ]; then
  mkdir -p "$IO" && find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
  selftest_geometry
  exit $?
fi

for S in $GEOM_SCREENS; do
  run_screen "$S" "1280,820" "1280x820"
  run_screen "$S" "1024,768" "1024x768"
done
# CDT-890 AC3: the design-system matrix — the four pages, light and dark, at
# the true 1440x900 and the 1280x820 desktop frames.
for S in $DS_SCREENS; do
  for T in $DS_THEMES; do
    run_screen_ds "$S" "$T" 1440 900 "1440x900"
    run_screen_ds "$S" "$T" 1280 820 "1280x820"
  done
done
# CDT-904 AC4/AC5: the width matrix — every top-level page's header and the
# run-detail overlay, light and dark, at the true 1440x900 and 1280x820 frames.
for S in $DSW_SCREENS; do
  for T in $DS_THEMES; do
    run_screen_width "$S" "$T" 1440 900 "1440x900"
    run_screen_width "$S" "$T" 1280 820 "1280x820"
  done
done
for S in $DSW_390_SCREENS; do
  for T in $DS_THEMES; do
    run_screen_width_390 "$S" "$T" "390-frame"
  done
done
# CDT-890 AC5: the computed-DOM token audit — every named page and panel at
# the 1440 frame, and the phone set at the true 390 px frame.
for S in $DS5_SCREENS; do
  run_screen_audit "$S" "1440x900" 1440 900 "1440,$((900 + CHROME_PX))" \
    "frame-ds.html?w=1440&h=900"
done
for S in $DS5_390_SCREENS; do
  run_screen_audit "$S" "390-frame" 390 844 "1280,900" "frame390.html"
done
run_screen "Phone" "390,844" "390x844"
run_screen_390 Phone "390-frame"
for S in $GEOM_390_SCREENS; do
  run_screen_390 "$S" "390-frame"
done

if [ "$FAILS" -gt 0 ]; then
  echo "geometry: FAIL — $FAILS failing row(s)"
  exit 1
fi
echo "geometry: PASS — the rail holds at both viewports in both states"
exit 0
