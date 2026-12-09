#!/usr/bin/env bash
# CDT-763-F5 (driver item SHOTS): crop a desktop acceptance shot to the page's
# own rows. Chromium 156 keeps 143 px of window chrome inside --window-size, so
# the capture is 1280x963 (frame-desktop.html): rows 0..819 are the page and
# rows 820..962 are the harness band. The band reads as a layout bug to the
# reviewer, so the shipped shot is the page: a 1280x820 PNG in which every row
# is page.
#
#   crop-shot.sh <in.png> <out.png> [width] [height]
#
# Defaults are the desktop shot: 1280x820. The crop is host-side — the pinned
# chief-conformance:cdt-714 image ships no pixel tool — and it is a pure netpbm
# pass: pngtopnm, pnmcut, pnmtopng. The crop never resamples, so the page's rows
# keep their bytes.
#
# CDT-763-F6 (driver item P1) adds the phone shot: `crop-shot.sh in out 390 844`
# cuts the frame-phone.html capture (500x990) to the page's own 390x844 rows.
# The frame sits at the capture's origin, so the crop needs no offset: rows
# 844..989 and columns 390..499 are harness, and the driver reads them as a
# layout bug.
#
# Fail closed: a missing tool, a missing input, a crop wider or taller than the
# input, an unsupported input type, or an output that is not the exact size
# names its own reason and exits non-zero.
set -euo pipefail

IN=${1:-}
OUT=${2:-}
W=${3:-1280}
H=${4:-820}

die() { echo "crop-shot: $*" >&2; exit 1; }

[ -n "$IN" ] && [ -n "$OUT" ] || die "usage: crop-shot.sh <in.png> <out.png> [width] [height]"
[ -f "$IN" ] || die "no such file: $IN"
case "$W$H" in
  ''|*[!0-9]*) die "width and height must be integers: ${W}x${H}" ;;
esac
for T in pngtopnm pnmcut pnmtopng pnmfile; do
  command -v "$T" >/dev/null 2>&1 || die "$T is absent — the crop is a netpbm pass (the container ships none)"
done

# pnmfile's reading, e.g. "stdin:  PPM raw, 1280 by 963  maxval 255".
parse() {
  sed -E 's/^.*:[[:space:]]*([A-Z]+)[[:space:]]+[a-z]+,[[:space:]]*([0-9]+)[[:space:]]*by[[:space:]]*([0-9]+).*/\1 \2 \3/'
}

read -r SRC_TYPE SRC_W SRC_H < <(pngtopnm "$IN" | pnmfile | parse)
[ -n "$SRC_W" ] || die "pnmfile read no size from $IN"
if [ "$W" -gt "$SRC_W" ] || [ "$H" -gt "$SRC_H" ]; then
  die "the crop ${W}x${H} is bigger than the input ${SRC_W}x${SRC_H}: the capture is not the page's frame"
fi
case "$SRC_TYPE" in
  PPM|PGM|PBM) ;;
  *) die "unsupported input type: $SRC_TYPE (the shot is an RGB PNG)" ;;
esac

tmp=$(mktemp "${TMPDIR:-/tmp}/crop-shot.XXXXXX.pnm")
trap 'rm -f "$tmp"' EXIT
pngtopnm "$IN" | pnmcut -left 0 -top 0 -width "$W" -height "$H" >"$tmp"
pnmtopng "$tmp" >"$OUT"

read -r OUT_TYPE OUT_W OUT_H < <(pngtopnm "$OUT" | pnmfile | parse)
if [ "$OUT_W" != "$W" ] || [ "$OUT_H" != "$H" ]; then
  die "the crop is ${OUT_W}x${OUT_H}, want ${W}x${H}"
fi
echo "crop-shot: $IN ${SRC_W}x${SRC_H} $SRC_TYPE -> $OUT ${OUT_W}x${OUT_H} $OUT_TYPE"
