#!/usr/bin/env bash
# CDT-714 T3 staging (SPEC-048 M2/M9): put one screen's two sides on disk so
# one pinned-container run measures each. Git holds no second copy of the
# page's markup and no copy of app code — the live side is staged from the
# delivered index.html/app.js/style.css and the reference side from the
# committed, generated reference page, and measure.js is appended to both.
#
#   stage.sh live <Screen> [dest-dir]   the live view: the page's own files,
#                                       stub fetch/EventSource, the recorded
#                                       journal fixture, the driver
#   stage.sh ref <Screen> [dest-dir]    the reference page + the driver
#   stage.sh probe [dest-dir]           the dump-timing probe (not a screen)
#
# The staged page is always index.html. The staged tree is the caller's:
# stage.sh prints its path on stdout and removes nothing.
#
# The live copy's remote font URLs are rewritten to the staged fonts/ — the
# same repo-local OFL woff2 bytes the reference pages load — so both sides
# measure against the same local font set (the SPEC-048 font-parity rule).
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../../../../../" && pwd)
REF="$ROOT/docs/mockups/chief-ui-canvas/reference"
GRAPH="$ROOT/docs/internal/control-plane/lifecycle-graph.json"

MODE=${1:-}
SCREEN=${2:-}
DEST=${3:-}

case "$MODE" in
  live|ref)
    [ -n "$SCREEN" ] || { echo "usage: stage.sh live|ref <Screen> [dest-dir]" >&2; exit 2; }
    case " Main Console Kanban Timeline ChatFirst RunDetail Palette Mobile Calm Triage " in
      *" $SCREEN "*) ;;
      *) echo "stage: unknown screen: $SCREEN" >&2; exit 2 ;;
    esac
    ;;
  probe) ;;
  *)
    echo "usage: stage.sh live|ref <Screen> [dest-dir]; stage.sh probe [dest-dir]" >&2
    exit 2
    ;;
esac

if [ -z "$DEST" ]; then
  DEST=$(mktemp -d "${TMPDIR:-/tmp}/cdt714-conf-$MODE.XXXX")
else
  mkdir -p "$DEST"
fi

# One boot file: the screen's config, and on the live side the recorded
# journal fixture and the lifecycle graph the page reads. The pick is the
# recorded run the drawer answers; it points at a fixture row.
PICK=$(jq -r '.provenance.pick // ""' "$HERE/fixture.json")
{
  printf 'window.__conf='
  if [ "$MODE" = live ]; then
    jq -nc --arg side "$MODE" --arg screen "$SCREEN" --arg pick "$PICK" \
      --slurpfile fx "$HERE/fixture.json" --slurpfile gr "$GRAPH" \
      '{side: $side, screen: $screen, pick: $pick, fixture: $fx[0], graph: $gr[0]}'
  else
    jq -nc --arg side "$MODE" --arg screen "$SCREEN" --arg pick "$PICK" \
      '{side: $side, screen: $screen, pick: $pick, fixture: null, graph: null}'
  fi
  printf ';\n'
} > "$DEST/conf-boot.js"

if [ "$MODE" = live ]; then
  cp "$HERE/fixture-view.js" "$DEST/"
  cp "$HERE/stream/stub.js" "$DEST/"
  cp "$WEB/app.js" "$DEST/"
  # The page's own paths are the server's; the harness serves it from a file
  # root. Fixtures and stubs load before app.js, the driver last (ruling r1).
  sed -e 's#src="/static/app.js"#src="app.js"#' \
      -e 's#href="/static/style.css"#href="style.css"#' \
      -e 's#<script src="app.js"></script>#<script src="conf-boot.js"></script><script src="fixture-view.js"></script><script src="stub.js"></script><script src="app.js"></script>#' \
      -e 's#</body>#<script src="measure.js"></script></body>#' \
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
# against the same local font set (the SPEC-048 font-parity rule).
mkdir -p "$DEST/fonts"
cp "$FONT_SRC"/*.woff2 "$DEST/fonts/"

cp "$HERE/measure.js" "$DEST/"
printf '%s\n' "$DEST"
