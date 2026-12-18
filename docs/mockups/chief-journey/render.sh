#!/usr/bin/env bash
# render.sh — render the chief-journey mockups to PNG through the project's
# sanctioned headless Chromium path: the pinned chief-conformance:cdt-714
# container running `chromium --headless --screenshot`, per
# docs/internal/chief-ui-acceptance.md § "Render mechanism (T23)". No other
# renderer is used, and none is substituted when the container is absent —
# the script fails closed and names what is missing (SPEC-056 AC10).
#
#   bash docs/mockups/chief-journey/render.sh [name ...]
#
# With no arguments it renders the whole set: every screen in light and dark.
# Screens are the HTML base names in this directory (needs, runs-list, ...).
#
# Geometry. Chromium 156 keeps 143 px of window chrome inside --window-size, so
# a desktop shot captures at --window-size=1440,1043 (a 1440x900 page viewport)
# and is cropped to 1440x900. Chromium clamps a small window: --window-size=390,
# 844 measures 500 wide, so a phone shot captures at 500,990 (a 500x847 page
# viewport); the phone pages paint their own 390x844 at the capture's origin and
# the crop keeps those rows and columns alone. The crop is the shipped netpbm
# pass, control-plane/cmd/chiefd/web/conformance/crop-shot.sh — the pinned image
# ships no pixel tool.
#
# Temp space is "${TMPDIR:-/tmp}" and is removed on exit; the only files the
# script leaves behind are the PNGs in this directory.
set -euo pipefail

PROG="render.sh"
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
MOCKUPS=$(CDPATH= cd -- "$HERE/.." && pwd)
IMAGE="chief-conformance:cdt-714"
CROP="$MOCKUPS/../../control-plane/cmd/chiefd/web/conformance/crop-shot.sh"
WORK=""   # a private mktemp dir, created after the pre-flight passes

die() { echo "$PROG: $*" >&2; exit 1; }

# ---- pre-flight: the sanctioned renderer, fail closed ------------------------
command -v docker >/dev/null 2>&1 \
  || die "docker is absent — the sanctioned renderer ($IMAGE) cannot run; install Docker (restart Docker Desktop / wsl --shutdown) and rerun"
docker image inspect "$IMAGE" >/dev/null 2>&1 \
  || die "the pinned image $IMAGE is absent — build it first (the conformance lanes never pull)"
for T in pngtopnm pnmcut pnmtopng pnmfile; do
  command -v "$T" >/dev/null 2>&1 \
    || die "$T is absent — the crop is a netpbm pass on the host (the container ships no pixel tool)"
done
[ -f "$CROP" ] || die "no crop script at $CROP"
[ -d "$MOCKUPS/chief-linear" ] || die "no design system at $MOCKUPS/chief-linear"

mkdir -p "${TMPDIR:-/tmp}"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-journey-render.XXXXXX") \
  || die "cannot create a private temp dir under ${TMPDIR:-/tmp}"
trap '[ -n "$WORK" ] && rm -rf "$WORK"' EXIT INT TERM

# ---- the shot set: <name> <theme> <device> -----------------------------------
SHOTS=""
add() { SHOTS="$SHOTS $1:light:$2 $1:dark:$2"; }
add needs desktop
add runs-list desktop
add runs-board desktop
add runs-timeline desktop
add run-detail-panel desktop
add run-detail-overlay desktop
add run-ticket-bar desktop
add run-ticket-dialog desktop
add chat desktop
add today desktop
add phone-needs phone
add phone-run-detail phone

ihdr() { # ihdr <png> -> "WxH" from the IHDR chunk, no image tool
  local f=$1
  [ -f "$f" ] || { echo "missing"; return 0; }
  od -An -tu1 -N24 "$f" | tr -s ' \n' ' ' | awk '{w=$17*16777216+$18*65536+$19*256+$20; h=$21*16777216+$22*65536+$23*256+$24; print w"x"h}'
}

want_size() { case $1 in (desktop) echo "1440x900" ;; (phone) echo "390x844" ;; esac; }
want_win()  { case $1 in (desktop) echo "1440,1043" ;; (phone) echo "500,990" ;; esac; }
want_crop() { case $1 in (desktop) echo "1440 900" ;; (phone) echo "390 844" ;; esac; }

render_one() { # render_one <name> <theme> <device>
  local name=$1 theme=$2 dev=$3 win cap out capname
  [ -f "$HERE/$name.html" ] || die "no such mockup: $HERE/$name.html"
  win=$(want_win "$dev"); capname="$name-$theme-cap.png"
  cap="$WORK/$capname"; out="$HERE/$name-$theme.png"
  # /w is the temp dir (the container's only writable mount besides /tmp) and
  # /m is docs/mockups, so the page's ../chief-linear/ui.css link resolves.
  # A rootless daemon maps the host uid to an unprivileged subuid inside the
  # container, so --user $(id -u) is denied on the capture mount there;
  # CHIEF_RENDER_USER=0:0 runs as the daemon's owner — this host user, the
  # temp dir's owner — on rootless hosts. Default keeps the host uid/gid.
  docker run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$WORK:/w" -v "$MOCKUPS:/m" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size="$win" --virtual-time-budget=3000 \
    --screenshot="/w/$capname" "file:///m/chief-journey/$name.html#$theme" \
    >"$WORK/$name-$theme.log" 2>&1 \
    || { sed -n '1,20p' "$WORK/$name-$theme.log" >&2; die "chromium failed on $name ($theme)"; }
  [ -f "$cap" ] || die "chromium wrote no capture for $name ($theme)"
  # shellcheck disable=SC2086 # want_crop prints exactly two integers
  bash "$CROP" "$cap" "$WORK/$name-$theme.png" $(want_crop "$dev") \
    || die "crop failed for $name ($theme)"
  mv -f "$WORK/$name-$theme.png" "$out" || die "cannot place $out"
  local got; got=$(ihdr "$out")
  [ "$got" = "$(want_size "$dev")" ] \
    || die "$out is $got, expected $(want_size "$dev")"
  echo "rendered $name-$theme.png ($got)"
}

SELECTED=${*:-}
for shot in $SHOTS; do
  name=${shot%%:*}
  rest=${shot#*:}; theme=${rest%%:*}; dev=${rest#*:}
  if [ -n "$SELECTED" ]; then
    case " $SELECTED " in *" $name "*) ;; *) continue ;; esac
  fi
  render_one "$name" "$theme" "$dev"
done
