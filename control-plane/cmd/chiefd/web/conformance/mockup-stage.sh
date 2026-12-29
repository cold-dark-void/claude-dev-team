#!/usr/bin/env bash
# Stage the shipped page with the verbatim approved-mockup fixture. This is a
# separate stager: the CDT-714 fixture.json lanes keep their existing rows.
#   mockup-stage.sh <screen> <dest-dir>
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
[ -n "$ROOT" ] || { echo "mockup-stage: no repo root" >&2; exit 1; }
FIXTURE="$HERE/mockup-fixture.json"
source "$HERE/phone-no-mockup.sh"
SCREEN=${1:-}
DEST=${2:-}
[ -n "$SCREEN" ] && [ -n "$DEST" ] || {
  echo "usage: mockup-stage.sh <screen> <dest-dir>" >&2; exit 2;
}
# These phone screens have no approved mockup. Stage their own dynamic screen
# from the recorded fixture rows instead of aliasing phone-needs.
for SLOT in $CDT904_NO_MOCKUP_PHONE; do
  PHONE_SCREEN=${SLOT%%:*}
  PHONE_RENDER=${SLOT#*:}
  if [ "$SCREEN" = "$PHONE_SCREEN" ]; then
    exec bash "$HERE/stage.sh" render "$PHONE_RENDER" "$DEST"
  fi
done
case " needs runs-list runs-board runs-timeline run-detail-overlay run-ticket-dialog chat today phone-needs phone-run-detail " in
  *" $SCREEN "*) ;;
  *) echo "mockup-stage: unknown screen: $SCREEN" >&2; exit 2 ;;
esac
[ -f "$FIXTURE" ] || { echo "mockup-stage: missing $FIXTURE" >&2; exit 1; }
mkdir -p "$DEST"
{
  printf 'window.__conf='
  jq -nc --arg screen "$SCREEN" --slurpfile fx "$FIXTURE" \
    '{side:"render",screen:$screen,pick:"CDT-854",fixture:$fx[0],graph:null,
      theme:"",ds:false,audit:false}'
  printf ';\n'
} > "$DEST/conf-boot.js"
cat >> "$DEST/conf-boot.js" <<'BOOT'
try {
  const theme = new URLSearchParams(location.search).get("theme");
  if (theme === "light" || theme === "dark") localStorage.setItem("chief.theme", theme);
} catch (err) { /* private mode */ }
BOOT
cp "$HERE/fixture-view.js" "$DEST/"
cp "$HERE/stream/stub.js" "$DEST/"
cp "$WEB/halt-question.js" "$DEST/"
cp "$WEB/app.js" "$DEST/"
cp "$HERE/cdt904-dom.js" "$DEST/"
sed -e 's#src="/static/app.js"#src="app.js"#' \
    -e 's#src="/static/halt-question.js"#src="halt-question.js"#' \
    -e 's#href="/static/style.css"#href="style.css"#' \
    -e "s#<script src=\"app.js\"></script>#<script src=\"conf-boot.js\"></script><script src=\"fixture-view.js\"></script><script src=\"stub.js\"></script><script src=\"app.js\"></script>#" \
    -e "s#</body>#<script src=\"cdt904-dom.js\"></script></body>#" \
    "$WEB/index.html" > "$DEST/index.html"
sed 's#url("/static/fonts/#url("fonts/#g' "$WEB/style.css" > "$DEST/style.css"
mkdir -p "$DEST/fonts"
cp "$WEB"/fonts/*.woff2 "$DEST/fonts/"
if [ "$SCREEN" = phone-needs ] || [ "$SCREEN" = phone-run-detail ]; then
  cp "$HERE/frame-phone.html" "$DEST/"
fi
printf '%s\n' "$DEST"
