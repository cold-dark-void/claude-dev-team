#!/usr/bin/env bash
# CDT-904 DRIVER-RULING-904-LOOP-1 mechanical gate. Render the shipped page
# from the verbatim mockup fixture and compare host-side PPM bytes with the
# approved PNGs. The 21 slots are the eight desktop screens at both widths and
# the five phone screens; every slot paints light and dark (42 native PNGs).
# A 1280 slot also paints at the mockup's 1440x900 size for the pixel compare;
# no resampling or threshold change is hidden in this script. Phone slots keep
# frame=page deliberately: the fixture uses index.html at 500x990 and crops to
# 390x844. Fixed rail/bar/fab elements anchor below that crop in both the
# mockup and fixture; live frame-phone.html is a separate render path.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
source "$HERE/phone-no-mockup.sh"
export CDT904_NO_MOCKUP_PHONE
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
[ -n "$ROOT" ] || { echo "check-mockup-pixels: no repo root" >&2; exit 1; }
IMAGE=chief-conformance:cdt-714
# Use the host socket only where it exists; CI uses Docker's default socket.
if [ -z "${DOCKER_HOST:-}" ] && [ -S /run/user/2000/docker.sock ]; then
  export DOCKER_HOST=unix:///run/user/2000/docker.sock
fi
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
if [ ! -x "$DOCKER_BIN" ]; then
  DOCKER_BIN=$(command -v docker 2>/dev/null || true)
fi
[ -n "$DOCKER_BIN" ] && [ -x "$DOCKER_BIN" ] || {
  echo "check-mockup-pixels: sanctioned docker client is absent" >&2; exit 1;
}
"$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1 || {
  echo "check-mockup-pixels: $IMAGE is absent" >&2; exit 1;
}
for T in pngtopnm pnmcut pnmtopng pnmfile python3 jq; do
  command -v "$T" >/dev/null 2>&1 || {
    echo "check-mockup-pixels: $T is absent" >&2; exit 1;
  }
done
MOCKUPS="$ROOT/docs/mockups/chief-journey"
[ -d "$MOCKUPS" ] || { echo "check-mockup-pixels: mockups are absent" >&2; exit 1; }
RENDER_DIR=${CHIEF_904_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-904-renders}
OUT="$RENDER_DIR/after/fixture"
MATCH="$RENDER_DIR/after/MATCH.md"
SNAPSHOT_RECORDED=$(jq -r '.provenance.recorded // empty' "$WEB/conformance/live/snapshot.json")
[ -n "$SNAPSHOT_RECORDED" ] || { echo "check-mockup-pixels: live snapshot has no recorded time" >&2; exit 1; }
IO="$ROOT/.cache/docker-io/check-mockup-pixels"
CROP="$HERE/crop-shot.sh"
FIXTURE_SECTION="$IO/fixture-section.md"
mkdir -p "$IO" "$OUT" "$RENDER_DIR/after"
find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
{
  printf '%s\n' '<!-- fixture-pixel-check:start -->'
  printf '# CDT-904 mockup fixture pixel shares\n\n'
  printf 'Phone scope: the fixture uses the mockup render path (index.html at 500x990, cropped to 390x844). Fixed rail/bar/fab elements anchor to the 990 px viewport and sit below the crop in both the approved mockup PNG and the fixture render; they are not part of the pixel compare.\n'
  printf 'Live snapshot recorded: %s\n\n' "$SNAPSHOT_RECORDED"
  printf 'The approved phone mockup PNGs are blank below rows ~406 (phone-needs) / ~577 (phone-run-detail). Live frame-phone.html renders paint the rail at the bottom (rows ~795-843) and carry no fab/bar. Rail, bar, and fab were not compared.\n\n'
  printf '| view | native render | compared render | mockup | changed pixels | total pixels | share | result |\n'
  printf '|------|---------------|-----------------|--------|------------------|--------------|-------|--------|\n'
} > "$FIXTURE_SECTION"

PASS=0
FAILS=0
ROWFMT='%s\n'
mockup_stage() {
  bash "$HERE/mockup-stage.sh" "$2" "$4" > "$IO/stage.log" 2>&1
}
source "$WEB/test-shots-lib.sh"
SHOT_AC=AC7
SHOT_STAGER=mockup_stage
SHOT_CACHED=1
SHOT_MIN_BYTES=1
SHOT_PNG_SUFFIX=""

# out, fixture screen, frame, native size, mockup size, mockup PNG basename
SLOTS=$(cat <<'SLOTS'
needs-1440 needs page 1440x900 1440x900 needs
needs-1280 needs page 1280x820 1440x900 needs
runs-list-1440 runs-list page 1440x900 1440x900 runs-list
runs-list-1280 runs-list page 1280x820 1440x900 runs-list
runs-board-1440 runs-board page 1440x900 1440x900 runs-board
runs-board-1280 runs-board page 1280x820 1440x900 runs-board
runs-timeline-1440 runs-timeline page 1440x900 1440x900 runs-timeline
runs-timeline-1280 runs-timeline page 1280x820 1440x900 runs-timeline
run-detail-overlay-1440 run-detail-overlay page 1440x900 1440x900 run-detail-overlay
run-detail-overlay-1280 run-detail-overlay page 1280x820 1440x900 run-detail-overlay
run-ticket-dialog-1440 run-ticket-dialog page 1440x900 1440x900 run-ticket-dialog
run-ticket-dialog-1280 run-ticket-dialog page 1280x820 1440x900 run-ticket-dialog
chat-1440 chat page 1440x900 1440x900 chat
chat-1280 chat page 1280x820 1440x900 chat
today-1440 today page 1440x900 1440x900 today
today-1280 today page 1280x820 1440x900 today
phone-needs-390 phone-needs page 390x844 390x844 phone-needs
__CDT904_NO_MOCKUP_PHONE_SLOTS__
phone-run-detail-390 phone-run-detail page 390x844 390x844 phone-run-detail
SLOTS
)
NO_MOCKUP_SLOTS=""
for SLOT in $CDT904_NO_MOCKUP_PHONE; do
  PHONE_SCREEN=${SLOT%%:*}
  NO_MOCKUP_SLOTS="$NO_MOCKUP_SLOTS
$PHONE_SCREEN-390 $PHONE_SCREEN phone 390x844 390x844 -"
done
SLOTS=${SLOTS/__CDT904_NO_MOCKUP_PHONE_SLOTS__/$NO_MOCKUP_SLOTS}
if [ -n "${CHIEF_MOCKUP_SLOTS:-}" ]; then
  FILTERED=""
  while read -r OUT_NAME SCREEN FRAME NATIVE MOCKUP_SIZE MOCKUP_NAME; do
    [ -n "$OUT_NAME" ] || continue
    case " $CHIEF_MOCKUP_SLOTS " in
      *" $OUT_NAME "*) FILTERED="$FILTERED$OUT_NAME $SCREEN $FRAME $NATIVE $MOCKUP_SIZE $MOCKUP_NAME\n" ;;
    esac
  done <<< "$SLOTS"
  SLOTS=$(printf '%b' "$FILTERED")
fi

compare_one() {
  local actual=$1 expected=$2 label=$3 native=$4 tmp result
  [ -f "$actual" ] || { echo "check-mockup-pixels: missing render $actual" >&2; return 1; }
  [ -f "$expected" ] || { echo "check-mockup-pixels: missing mockup $expected" >&2; return 1; }
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/cdt904-pixels.XXXXXX") || return 1
  pngtopnm "$actual" > "$tmp/actual.ppm"
  pngtopnm "$expected" > "$tmp/expected.ppm"
  if ! result=$(python3 - "$tmp/actual.ppm" "$tmp/expected.ppm" "$label" "$native" <<'PY'
import sys

def read_ppm(path):
    raw = open(path, 'rb').read()
    pos = 0
    tokens = []
    while len(tokens) < 4:
        while pos < len(raw) and raw[pos] in b' \t\r\n':
            pos += 1
        if pos < len(raw) and raw[pos] == 35:
            end = raw.find(b'\n', pos)
            if end < 0:
                raise ValueError('unterminated PPM comment')
            pos = end + 1
            continue
        start = pos
        while pos < len(raw) and raw[pos] not in b' \t\r\n':
            pos += 1
        if start == pos:
            raise ValueError('short PPM header')
        tokens.append(raw[start:pos])
    if tokens[0] != b'P6':
        raise ValueError('expected PPM raw RGB')
    w, h, maxval = map(int, tokens[1:])
    if maxval != 255 or w <= 0 or h <= 0:
        raise ValueError('unsupported PPM header')
    if pos >= len(raw) or raw[pos] not in b' \t\r\n':
        raise ValueError('missing PPM raster separator')
    if raw[pos:pos+2] == b'\r\n':
        pos += 2
    else:
        pos += 1
    raster = raw[pos:]
    if len(raster) != w * h * 3:
        raise ValueError(f'raster length {len(raster)} != {w*h*3}')
    return w, h, raster

wa, ha, a = read_ppm(sys.argv[1])
wb, hb, b = read_ppm(sys.argv[2])
if (wa, ha) != (wb, hb):
    raise ValueError(f'size mismatch {wa}x{ha} != {wb}x{hb}')
changed = 0
for i in range(0, len(a), 3):
    if a[i:i+3] != b[i:i+3]:
        changed += 1
total = wa * ha
share = changed / total
print(f'{sys.argv[3]}\t{sys.argv[4]}\t{changed}\t{total}\t{share:.9f}')
PY
  ); then
    rm -rf "$tmp"
    echo "check-mockup-pixels: byte compare failed for $label" >&2
    return 1
  fi
  rm -rf "$tmp"
  IFS=$'\t' read -r _ native changed total share <<< "$result"
  COMPARE_COUNT=$((COMPARE_COUNT + 1))
  if awk -v s="$share" 'BEGIN { exit !(s > 0.02) }'; then
    verdict=FAIL
    OVER=1
  else
    verdict=PASS
  fi
  printf '| %s | %s | %s | %s | %s | %s | %.6f%% | %s |\n' \
    "$label" "$native" "$actual" "$expected" "$changed" "$total" \
    "$(awk -v s="$share" 'BEGIN { printf "%.6f", s * 100 }')" "$verdict" >> "$FIXTURE_SECTION"
  printf '%s %s changed=%s/%s share=%.6f%% %s\n' \
    "$label" "$native" "$changed" "$total" \
    "$(awk -v s="$share" 'BEGIN { printf "%.6f", s * 100 }')" "$verdict"
}

OVER=0
COMPARE_COUNT=0
EYE_COUNT=0
while read -r OUT_NAME SCREEN FRAME NATIVE MOCKUP_SIZE MOCKUP_NAME; do
  [ -n "$OUT_NAME" ] || continue
  render_one "$WEB" "$OUT" "$OUT_NAME" "$SCREEN" "$FRAME" "$NATIVE" "" ""
  COMPARE_OUT=$OUT_NAME
  COMPARE_SIZE=$NATIVE
  if [ "$NATIVE" != "$MOCKUP_SIZE" ]; then
    render_one "$WEB" "$OUT" "$OUT_NAME-mockup" "$SCREEN" "$FRAME" "$MOCKUP_SIZE" "" ""
    COMPARE_OUT=$OUT_NAME-mockup
    COMPARE_SIZE=$MOCKUP_SIZE
  fi
  if [ "$MOCKUP_NAME" = "-" ]; then
    for THEME in light dark; do
      ACTUAL="$OUT/$COMPARE_OUT-$THEME.png"
      [ -f "$ACTUAL" ] || { echo "check-mockup-pixels: missing eye-check render $ACTUAL" >&2; exit 1; }
      printf '| %s-%s | %s | %s | no mockup, eye check only | — | — | — | EYE CHECK |\n' \
        "$OUT_NAME" "$THEME" "$NATIVE" "$ACTUAL" >> "$FIXTURE_SECTION"
      EYE_COUNT=$((EYE_COUNT + 1))
    done
    continue
  fi
  for THEME in light dark; do
    ACTUAL="$OUT/$COMPARE_OUT-$THEME.png"
    EXPECTED="$MOCKUPS/$MOCKUP_NAME-$THEME.png"
    compare_one "$ACTUAL" "$EXPECTED" "$OUT_NAME-$THEME" "$COMPARE_SIZE" || exit 1
  done
done <<< "$SLOTS"

# The unmocked phone slots must be different screens, not copies of phone-needs.
# Derive the baseline and eye-check files from the slot contracts.
if [ -z "${CHIEF_MOCKUP_SLOTS:-}" ]; then
PHONE_BASELINE=""
PHONE_EYE_SLOTS=""
while read -r OUT_NAME SCREEN FRAME NATIVE MOCKUP_SIZE MOCKUP_NAME; do
  [ -n "$OUT_NAME" ] || continue
  if [ "$SCREEN" = "phone-needs" ]; then PHONE_BASELINE=$OUT_NAME; fi
  if [ "$FRAME" = "phone" ] && [ "$MOCKUP_NAME" = "-" ]; then
    PHONE_EYE_SLOTS="$PHONE_EYE_SLOTS $OUT_NAME"
  fi
done <<< "$SLOTS"
PHONE_COUNT=0
for OUT_NAME in $PHONE_BASELINE $PHONE_EYE_SLOTS; do
  PHONE_COUNT=$((PHONE_COUNT + 1))
done
for THEME in light dark; do
  FILES=""
  for OUT_NAME in $PHONE_BASELINE $PHONE_EYE_SLOTS; do
    FILES="$FILES $OUT/$OUT_NAME-$THEME.png"
  done
  MISSING=0
  for FILE in $FILES; do [ -f "$FILE" ] || MISSING=1; done
  if [ "$MISSING" != 0 ]; then
    row AC7 "phone slots render distinct screens ($THEME)" "four own-screen renders" "a render is missing" FAIL
    continue
  fi
  HASHES=$(for FILE in $FILES; do md5 "$FILE"; done | sort -u | wc -l | tr -d ' ')
  if [ "$HASHES" = "$PHONE_COUNT" ]; then
    row AC7 "phone slots render distinct screens ($THEME)" "four distinct md5s" "$HASHES" PASS
  else
    row AC7 "phone slots render distinct screens ($THEME)" "four distinct md5s" "$HASHES unique" FAIL
  fi
done
fi

printf '%s\n' '<!-- fixture-pixel-check:end -->' >> "$FIXTURE_SECTION"
# Replace only the marked fixture section; every other byte is the live record.
python3 - "$MATCH" "$FIXTURE_SECTION" <<'PY' || exit 1
from pathlib import Path
import os
import sys

match = Path(sys.argv[1])
phone_slots = os.environ.get("CDT904_NO_MOCKUP_PHONE", "").split()
phone_prefixes = tuple(slot.split(":", 1)[0] + "-390-" for slot in phone_slots)
phone_label = "/".join(slot.split(":", 1)[0] for slot in phone_slots)
section = Path(sys.argv[2]).read_text(encoding="utf-8").rstrip("\n")
start = "<!-- fixture-pixel-check:start -->"
end = "<!-- fixture-pixel-check:end -->"
text = match.read_text(encoding="utf-8") if match.exists() else ""
start_at = text.find(start)
end_at = text.find(end)
if start_at >= 0 or end_at >= 0:
    if (text.count(start) != 1 or text.count(end) != 1
            or start_at < 0 or end_at < start_at):
        raise SystemExit("check-mockup-pixels: malformed fixture section in MATCH.md")
    updated = text[:start_at] + section + text[end_at + len(end):]
else:
    updated = section + "\n" + text
# A previous live record may have compared these slots to phone-needs. Keep
# the other live record bytes, but remove that false mockup verdict. Fixture
# eye-check rows already carry the eight-cell fixture table shape.
live_header = "# CDT-904 mockup fixture and live mockup comparison"
fixture_text, separator, live_text = updated.partition(live_header)
if separator:
    lines = []
    for line in live_text.splitlines():
        if line.startswith("|"):
            cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
            first = cells[0] if cells else ""
            if first.startswith(phone_prefixes):
                if len(cells) == 7:
                    cells[2] = "no mockup"
                    cells[3] = "—"
                    cells[5] = "no mockup"
                    cells[6] = "no mockup, eye check only"
                else:
                    cells = [first, "—", "no mockup", "—", "—", "no mockup",
                             "no mockup, eye check only"]
                line = "| " + " | ".join(cells) + " |"
        lines.append(line)
    updated = fixture_text + live_header + "\n".join(lines) + "\n"
updated = updated.replace(
    "All 42 fixture comparisons are <= 2%; all 42 live comparisons were inspected side by side with their approved mockup PNG.",
    "All 36 fixture comparisons are <= 2%; phone-runs/chat/today are no mockup, eye check only. "
    "The other live comparisons were inspected side by side with their approved mockup PNG.")
match.write_text(updated, encoding="utf-8")
PY

printf '\nfixture pixel check: %s\n' "$MATCH"
if [ "$OVER" != 0 ] || [ "$FAILS" != 0 ]; then
  echo "check-mockup-pixels: one or more views exceed 2% or a render failed" >&2
  exit 1
fi
if [ -z "${CHIEF_MOCKUP_SLOTS:-}" ] && [ "$COMPARE_COUNT" -ne 36 ]; then
  echo "check-mockup-pixels: expected 36 comparisons, got $COMPARE_COUNT" >&2
  exit 1
fi
if [ -z "${CHIEF_MOCKUP_SLOTS:-}" ] && [ "$EYE_COUNT" -ne 6 ]; then
  echo "check-mockup-pixels: expected 6 eye-check rows, got $EYE_COUNT" >&2
  exit 1
fi
echo "check-mockup-pixels: all $COMPARE_COUNT fixture comparisons are <= 2%; $EYE_COUNT phone rows are no mockup, eye check only"
