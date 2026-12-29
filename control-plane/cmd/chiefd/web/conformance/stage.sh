#!/usr/bin/env bash
# CDT-714 T3 staging (SPEC-048 M2/M9): put one screen's two sides on disk so
# one pinned-container run measures each. Git holds no second copy of the
# page's markup and no copy of app code — the live side is staged from the
# delivered index.html/app.js/style.css and the reference side from the
# committed, generated reference page, and measure.js is appended to both.
#
#   stage.sh live <Screen> <dest-dir>   the live view: the page's own files,
#                                       stub fetch/EventSource, the recorded
#                                       journal fixture, the driver
#   stage.sh ref <Screen> <dest-dir>    the reference page + the driver
#   stage.sh render <Screen> <dest-dir> the live view for the acceptance
#                                       renders (T23): the fixture and the
#                                       stubs, render-boot.js for the theme
#                                       and the open action, no driver.
#                                       Phone ships frame-phone.html too, the
#                                       390 px frame the phone shots shoot
#                                       (P2-1); CDT-872 AC4/AC5 gives the same
#                                       frame to PhoneNeeds (the phone's
#                                       Needs-you page) and PhoneDetail (its
#                                       run-detail sheet)
#                                       A desktop shot then runs through
#                                       crop-shot.sh (CDT-763-F5): the shipped
#                                       PNG is the page's own 1280x820 rows,
#                                       not the 1280x963 capture
#   stage.sh probe <dest-dir>           the dump-timing probe (not a screen)
#
# The staged page is always index.html. The staged tree is the caller's:
# stage.sh prints its path on stdout and removes nothing.
#
# <dest-dir> is required for every mode (SPEC-049 M1/M2, CDT-785): a container
# mounts a run-stable path, so stage.sh mints no temp folder of its own. The
# fixed, reused roots are .cache/docker-io/<tool>/ at the repo root
# (gitignored) — each lane creates and clears its own root, stages below it,
# and mounts that root, never a per-run subpath.
#
# The live copy's remote font URLs are rewritten to the staged fonts/ — the
# same repo-local OFL woff2 bytes the reference pages load — so both sides
# measure against the same local font set (the SPEC-048 font-parity rule).
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
source "$HERE/phone-no-mockup.sh"
NO_MOCKUP_RENDER=""
for SLOT in $CDT904_NO_MOCKUP_PHONE; do
  NO_MOCKUP_RENDER="$NO_MOCKUP_RENDER ${SLOT#*:}"
done
# The repo root owns the committed reference/mockup assets this script stages
# from, and the fixed container-I/O roots the lanes mount. Resolve from $HERE,
# not the cwd, so the script works from any directory (the lanes' form). Fail
# closed without it.
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "stage: no repo root at $HERE (git rev-parse --show-toplevel) — cannot resolve the fixed container-I/O folder (SPEC-049 M1)" >&2
  exit 1
fi
REF="$ROOT/docs/mockups/chief-ui-canvas/reference"
GRAPH="$ROOT/docs/internal/control-plane/lifecycle-graph.json"

MODE=${1:-}
SCREEN=${2:-}
DEST=${3:-}
if [ "$MODE" = probe ]; then
  # probe has no screen argument: its one argument is the destination.
  DEST=${2:-}
  SCREEN=
fi

case "$MODE" in
  live|ref|render)
    [ -n "$SCREEN" ] || { echo "usage: stage.sh live|ref|render <Screen> <dest-dir>" >&2; exit 2; }
    case " Runs Needs Detail Today Kanban Timeline Chat RunTicket RunTicketChat RunTicketRuns RunTicketResult RunTicketError Phone PhoneNeeds PhoneDetail$NO_MOCKUP_RENDER " in
      *" $SCREEN "*) ;;
      *) echo "stage: unknown screen: $SCREEN" >&2; exit 2 ;;
    esac
    ;;
  probe) ;;
  *)
    echo "usage: stage.sh live|ref|render <Screen> <dest-dir>; stage.sh probe <dest-dir>" >&2
    exit 2
    ;;
esac

# SPEC-049 M1: no mktemp fallback. A dest-dir is required so every staged tree
# lands under a path the caller owns and reuses.
if [ -z "$DEST" ]; then
  echo "stage: dest-dir is required (SPEC-049 M1) — stage into the caller's fixed, reused folder (the lane root $ROOT/.cache/docker-io/<tool>); usage: stage.sh live|ref|render <Screen> <dest-dir>; stage.sh probe <dest-dir>" >&2
  exit 2
fi
# SPEC-049 M2 gives the create-and-clear duty to the lane that owns a fixed
# folder. stage.sh stages only into the caller's <dest-dir>, so it creates no
# folder of its own: a root it made and never wrote would be a fixed folder
# nothing clears.
mkdir -p "$DEST"

# One boot file: the screen's config, and on the live side the recorded
# journal fixture and the lifecycle graph the page reads. The pick is the
# recorded run the drawer answers; it points at a fixture row. A screen whose
# artboard draws its drawer on another run overrides it in
# provenance.picks (CDT-763-F2: the runs screen keeps the default
# cdt-671-progress-signal, the run chief-linear's runs.html draws; every
# screen keeps provenance.pick until a screen's artboard says otherwise).
PICK=$(jq -r --arg s "$SCREEN" \
  '.provenance.picks[$s] // .provenance.pick // ""' "$HERE/fixture.json")
# CDT-890 AC3: the geometry lane measures the same DOM in light and dark, so the
# stage seeds the page's own theme key before app.js boots. Empty (the default)
# seeds nothing and the page keeps its stored theme. CHIEF_STAGE_DS marks the
# CDT-890 design-system matrix runs, whose extra rows geometry.js emits only
# there.
STAGE_THEME=${CHIEF_STAGE_THEME:-}
case "$STAGE_THEME" in
  light|dark) ;;
  "") ;;
  *) echo "stage: CHIEF_STAGE_THEME must be light or dark (got: $STAGE_THEME)" >&2; exit 2 ;;
esac
STAGE_DS=${CHIEF_STAGE_DS:+true}
# CDT-890 AC5: the computed-DOM token audit's own flag — the AC5 screen set
# (Detail, RunTicket, the board, the timeline, the phone) audits the shipped
# DOM's token values without the AC3 matrix's head/toolbar geometry rows.
STAGE_AUDIT=${CHIEF_STAGE_AUDIT:+true}
{
  printf 'window.__conf='
  if [ "$MODE" = ref ]; then
    jq -nc --arg side "$MODE" --arg screen "$SCREEN" --arg pick "$PICK" \
      --arg theme "$STAGE_THEME" --argjson ds "${STAGE_DS:-false}" \
      --argjson audit "${STAGE_AUDIT:-false}" \
      '{side: $side, screen: $screen, pick: $pick, fixture: null, graph: null,
        theme: $theme, ds: $ds, audit: $audit}'
  else
    jq -nc --arg side "$MODE" --arg screen "$SCREEN" --arg pick "$PICK" \
      --arg theme "$STAGE_THEME" --argjson ds "${STAGE_DS:-false}" \
      --argjson audit "${STAGE_AUDIT:-false}" \
      --slurpfile fx "$HERE/fixture.json" --slurpfile gr "$GRAPH" \
      '{side: $side, screen: $screen, pick: $pick, fixture: $fx[0], graph: $gr[0],
        theme: $theme, ds: $ds, audit: $audit}'
  fi
  printf ';\n'
  if [ -n "$STAGE_THEME" ]; then
    printf 'try{localStorage.setItem("chief.theme","%s");}catch(err){}\n' "$STAGE_THEME"
  fi
} > "$DEST/conf-boot.js"

if [ "$MODE" = live ] || [ "$MODE" = render ]; then
  cp "$HERE/fixture-view.js" "$DEST/"
  cp "$HERE/stream/stub.js" "$DEST/"
  # The page's one halt-question reader rides the staged page's own tag, which
  # the sed below moves off /static/. It loads before fixture-view.js (whose
  # fold reads the sentence), so the staged fold and the shipped board share it.
  cp "$WEB/halt-question.js" "$DEST/"
  cp "$WEB/app.js" "$DEST/"
  cp "$HERE/cdt904-dom.js" "$DEST/"
  # The page's own paths are the server's; the harness serves it from a file
  # root. Fixtures and stubs load before app.js, the driver last (ruling r1).
  # The render mode slots render-boot.js into the pre-app chain (T23): the
  # theme seed must land before app.js's own boot reads it. The open action
  # rides the boot's load listener.
  if [ "$MODE" = live ]; then
    PRE='<script src="conf-boot.js"></script><script src="fixture-view.js"></script><script src="stub.js"></script>'
    TAIL='<script src="cdt904-dom.js"></script><script src="measure.js"></script>'
  else
    cp "$HERE/render-boot.js" "$DEST/"
    # Every shot rides a frame harness: chromium 156 reserves 143 px of window
    # chrome inside --window-size, so a direct window never lays out at the
    # shot's size (P2-1: --window-size=390,844 clamps to innerWidth 500;
    # --window-size=1280,820 measures innerHeight 677). Ship the frame the
    # screen shoots through: the 390 px frame for the phone, the 1280x820 frame
    # for the desktop screens.
    case " Phone PhoneNeeds PhoneDetail$NO_MOCKUP_RENDER " in
      *" $SCREEN "*) cp "$HERE/frame-phone.html" "$DEST/" ;;
      *) cp "$HERE/frame-desktop.html" "$DEST/" ;;
    esac
    PRE='<script src="conf-boot.js"></script><script src="fixture-view.js"></script><script src="stub.js"></script><script src="render-boot.js"></script>'
    TAIL='<script src="cdt904-dom.js"></script>'
  fi
  sed -e 's#src="/static/app.js"#src="app.js"#' \
      -e 's#src="/static/halt-question.js"#src="halt-question.js"#' \
      -e 's#href="/static/style.css"#href="style.css"#' \
      -e "s#<script src=\"app.js\"></script>#$PRE<script src=\"app.js\"></script>#" \
      -e "s#</body>#$TAIL</body>#" \
      "$WEB/index.html" > "$DEST/index.html"
  # The @font-face families stay identical; only the URL moves to the staged fonts/.
  sed 's#url("/static/fonts/#url("fonts/#g' "$WEB/style.css" > "$DEST/style.css"
  FONT_SRC="$WEB/fonts"
elif [ "$MODE" = ref ]; then
  sed -e 's#</body>#<script src="conf-boot.js"></script><script src="measure.js"></script></body>#' \
      "$REF/$SCREEN.html" > "$DEST/index.html"
  FONT_SRC="$REF/fonts"
else
  cp "$HERE/probe.html" "$DEST/index.html"
  FONT_SRC="$WEB/fonts"
fi

# Every staged page loads the repo-local OFL woff2 set, so both sides measure
# against the same local font set (the SPEC-048 font-parity rule). The render
# mode ships no measurement driver.
mkdir -p "$DEST/fonts"
cp "$FONT_SRC"/*.woff2 "$DEST/fonts/"

if [ "$MODE" != render ]; then
  cp "$HERE/measure.js" "$DEST/"
fi
printf '%s\n' "$DEST"
