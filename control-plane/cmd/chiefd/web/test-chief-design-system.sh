#!/usr/bin/env bash
# CDT-904 AC1/AC2/AC5: the ported sheet's token/line contract and the visible
# mockup DOM. This lane dumps DOM only; it does not create render artifacts.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
ROOT=$(cd "$PLANE/.." && pwd)
CSS="$WEB/style.css"
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
MOCK="$ROOT/docs/mockups/chief-journey"
STAGE="$CONF/stage.sh"
source "$CONF/phone-no-mockup.sh"
export CDT904_NO_MOCKUP_PHONE
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
IMAGE=chief-conformance:cdt-714
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}

ROWFMT='%-4s %-46s %-34s %-30s %s\n'
PASS=0
FAILS=0
row() {
  if [ "$#" -ne 5 ]; then
    printf "$ROWFMT" "${1:-?}" "${2:-?}" "five arguments" "$# arguments" FAIL
    FAILS=$((FAILS + 1)); return
  fi
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = FAIL ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}
section() { printf '\n== %s\n' "$*"; printf "$ROWFMT" ac check expected actual result; }
die() { echo "chief-design-system: $*" >&2; exit 2; }

for F in "$CSS" "$UI_CSS" "$STAGE" "$CONF/phone-no-mockup.sh"; do [ -f "$F" ] || die "no shipped file: $F"; done
[ -x "$DOCKER_BIN" ] || die "no sanctioned container client: $DOCKER_BIN"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/cdt904-ds.XXXXXX") || die "no scratch dir"
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

cat > "$WORK/tokens.py" <<'PY'
import re, sys
style_path, ui_path, mock_dir = sys.argv[1:]
style = open(style_path).read()
ui = open(ui_path).read()
styles = [ui]
import glob
for path in glob.glob(mock_dir + '/*.html'):
    text = open(path).read()
    styles.extend(re.findall(r'<style[^>]*>(.*?)</style>', text, re.S | re.I))
allowed = '\n'.join(styles)
colour = re.compile(r'#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)|hsla?\([^)]*\)', re.I)
size = re.compile(r'(?<![\w-])-?(?:\d*\.)?\d+(?:px|rem|em|vh|vw|vmin|vmax|%)(?![\w-])', re.I)
norm = lambda s: re.sub(r'\s+', '', s).lower()
allowed_colours = {norm(x) for x in colour.findall(allowed)}
allowed_sizes = {norm(x) for x in size.findall(allowed)}
missing = []
for value in sorted(set(colour.findall(style))):
    if norm(value) not in allowed_colours:
        missing.append('colour ' + value)
for value in sorted(set(size.findall(style))):
    if norm(value) not in allowed_sizes:
        missing.append('size ' + value)
tokens = set(re.findall(r'var\((--[a-zA-Z0-9-]+)', style))
known_tokens = set(re.findall(r'(--[a-zA-Z0-9-]+)\s*:', allowed))
missing.extend('token ' + token for token in sorted(tokens - known_tokens))
lines = len(style.splitlines())
# CDT-959 moves only the three font src routes to the served /static/fonts/
# paths; the design-system prefix is otherwise byte-identical.
prefix_style = style.replace('url("/static/fonts/', 'url("../chief-ui-canvas/reference/fonts/')
if not prefix_style.startswith(ui):
    missing.append('ui.css prefix')
if lines >= 400:
    missing.append('line cap %d' % lines)
if missing:
    print('; '.join(missing))
    sys.exit(1)
print('%d lines; all colour/size literals and var() tokens are approved' % lines)
PY

section "AC1 — ui.css tokens, scoped mockup sizes, and the 400-line cap"
TOKEN_OUT=$(python3 "$WORK/tokens.py" "$CSS" "$UI_CSS" "$MOCK" 2>&1)
TOKEN_RC=$?
if [ "$TOKEN_RC" = 0 ]; then
  row AC1 "the ported sheet uses only approved tokens and stays under 400 lines" "valid" "$TOKEN_OUT" PASS
else
  row AC1 "the ported sheet uses only approved tokens and stays under 400 lines" "valid" "$TOKEN_OUT" FAIL
fi

cat > "$WORK/structure.py" <<'PY'
from html.parser import HTMLParser
import os
import sys
VOID = {'area','base','br','col','embed','hr','img','input','link','meta','param','source','track','wbr'}
class Node:
    def __init__(self, tag='', attrs=(), parent=None):
        self.tag, self.attrs, self.parent, self.children = tag, dict(attrs), parent, []
class Parser(HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.root = Node('root'); self.cur = self.root
    def handle_starttag(self, tag, attrs):
        node = Node(tag, attrs, self.cur); self.cur.children.append(node)
        if tag not in VOID: self.cur = node
    def handle_startendtag(self, tag, attrs):
        self.handle_starttag(tag, attrs); self.handle_endtag(tag)
    def handle_endtag(self, tag):
        node = self.cur
        while node is not self.root:
            if node.tag == tag:
                self.cur = node.parent; return
            node = node.parent
    def handle_data(self, data): pass
def parse(path):
    parser = Parser(); parser.feed(open(path, errors='replace').read()); return parser.root
def body(node):
    if node.tag == 'body': return node
    for child in node.children:
        found = body(child)
        if found: return found
def hidden(node):
    attrs = node.attrs
    return 'hidden' in attrs or attrs.get('aria-hidden') == 'true' or 'display:none' in attrs.get('style', '').replace(' ', '').lower()
def tops(root, mockup=False):
    result = []
    for child in body(root).children:
        if child.tag in ('script', 'style'): continue
        if not mockup and hidden(child): continue
        result.append(child)
    return result
def descriptor(node): return node.tag, tuple(sorted(node.attrs.get('class', '').split()))
def walk(node, out):
    if node.tag not in ('script', 'style'): out.append(descriptor(node))
    for child in node.children: walk(child, out)
    return out
def descriptors(root, mockup=False):
    out = []
    for node in tops(root, mockup): walk(node, out)
    return out

mock_path, dump_path, screen = sys.argv[1:]
expected_root = parse(mock_path)
actual_root = parse(dump_path)
expected = set(descriptors(expected_root, True))
actual = set(descriptors(actual_root))
common_tags = {'aside', 'nav', 'main', 'header', 'h1', 'form', 'input', 'textarea'}
required = {
    'needs': {'ws','foot','body','now','inbox','it','tx','a','b1','c','kv','opt','log','h3','acts'},
    'runs-list': {'modes','tab','list','grp','row','id','ti','m','ph','chip','age','acts'},
    'runs-board': {'board','col','card','top','ti','bot','why','n','acts'},
    'runs-timeline': {'axis','lane','who','tr','acts'},
    'run-detail-overlay': {'ov','dim','card2','tabs','cols','kv','h3','acts'},
    'run-ticket-dialog': {'ov','dlg','form','ch','pv','acts'},
    'chat': {'thread','msg','bub','run','meta','composer','ctx','kv','acts'},
    'today': {'wrap','counts','count','box','line','id','ti','tag','acts'},
    'phone-needs': {'ph-h','card','top','ti','rail'},
    'phone-run-detail': {'ph-h','row','dim','sheet','tabs','kv','acts','rail'},
}
no_mockup_phone = {
    slot.split(':', 1)[0]
    for slot in os.environ.get('CDT904_NO_MOCKUP_PHONE', '').split()
}
if screen in no_mockup_phone:
    required[screen] = {'ph-h','card','top','ti','rail'}
if screen in ('phone-chat', 'phone-today'):
    required[screen] = {'ph-h','rail'}
required = required[screen]
required_tags = common_tags | ({'a'} if screen in ('runs-list','runs-board','runs-timeline','chat','today','phone-run-detail') else set())
missing = []
for tag, classes in sorted(expected):
    # AC16 retires the top-level Today/Runs back link.
    if screen in {'runs-list','runs-board','runs-timeline','today'} and tag == 'a' and set(classes) == {'b','g'}: continue
    if tag not in required_tags and not (set(classes) & required): continue
    need = tuple(c for c in classes if not (screen == 'chat' and c == 'me'))
    if not any(at == tag and set(need).issubset(set(ac)) for at, ac in actual):
        missing.append(tag + ('.' + '.'.join(need) if need else ''))
if screen == 'phone-chat':
    for tag, class_name in [('div','thread'),('div','msg'),('div','bub'),('div','composer')]:
        if not any(at == tag and class_name in ac for at, ac in actual):
            missing.append(tag + '.' + class_name)
if screen == 'phone-today':
    for tag, class_name in [('div','wrap'),('div','counts'),('div','count'),('div','box'),
                            ('a','line'),('span','id'),('span','ti'),('span','tag')]:
        if not any(at == tag and class_name in ac for at, ac in actual):
            missing.append(tag + '.' + class_name)
# A visible top-level node must be one of the mockup's own top-level shells.
state_classes = {'light','dark','on','off','sel','selected','me','open','cur'}
expected_tops = {descriptor(node) for node in tops(expected_root, True)}
for node in tops(actual_root):
    tag, classes = descriptor(node)
    candidates = [c for c in expected_tops if c[0] == tag]
    if not candidates:
        missing.append('invented top-level ' + tag + ('.' + '.'.join(classes) if classes else ''))
        continue
    normalized = set(classes) - state_classes
    if not any((set(c[1]) - state_classes) == normalized for c in candidates):
        missing.append('top-level shell ' + tag + ('.' + '.'.join(classes) if classes else ''))
if missing:
    print('; '.join(sorted(set(missing))))
    sys.exit(1)
print('%d visible landmark signatures match %s' % (len(actual), mock_path.rsplit('/', 1)[-1]))
PY

# The phone probe replaces the outer frame with the iframe's settled body. The
# shipped page and the staged app remain untouched; this is dump-only plumbing.
write_phone_probe() {
  cat > "$1/probe-frame.html" <<'HTML'
<!doctype html><html><body style="margin:0">
<iframe id="f" src="index.html" width="390" height="844" scrolling="no" style="border:0;display:block"></iframe>
<script>
var f = document.getElementById('f');
f.src = 'index.html' + location.search;
f.addEventListener('load', function () {
  setTimeout(function () {
    var d = f.contentDocument, w = f.contentWindow, doc = d.documentElement;
    var visible = function (n) {
      if (!n || n.hidden || n.getAttribute('aria-hidden') === 'true') return false;
      for (var p = n; p && p !== d.body; p = p.parentElement) {
        if (p.hidden || p.getAttribute('aria-hidden') === 'true' || w.getComputedStyle(p).display === 'none') return false;
      }
      var r = n.getBoundingClientRect();
      return r.width > 0 && r.height > 0;
    };
    var aside = d.querySelector('aside');
    var sideGone = !aside || !visible(aside);
    var leaves = Array.from(d.querySelectorAll('body *')).filter(function (n) {
      return n.children.length === 0 && n.textContent.trim() && visible(n)
        && n.getBoundingClientRect().left >= 0;
    });
    var left = leaves.length ? Math.min.apply(null, leaves.map(function (n) {
      return n.getBoundingClientRect().left;
    })) : -1;
    var rail = d.querySelector('.rail');
    var rr = rail && visible(rail) ? rail.getBoundingClientRect() : null;
    var controls = Array.from(d.querySelectorAll('button, input, textarea, select, .b, .rail a')).filter(function (n) {
      if (!visible(n)) return false;
      var r = n.getBoundingClientRect();
      return r.bottom > 0 && r.top < w.innerHeight && r.right > 0 && r.left < w.innerWidth;
    });
    var controlOff = controls.filter(function (n) {
      var r = n.getBoundingClientRect();
      if (r.left < -0.5 || r.right > w.innerWidth + 0.5) return true;
      if (rr && n.closest('.rail') === null && r.bottom > rr.top + 0.5 && r.top < rr.bottom - 0.5) return true;
      return false;
    }).map(function (n) { return n.textContent.trim() || n.tagName; });
    var phoneDetail = null;
    if (d.querySelector('.sheet')) {
      var band = d.querySelector('.grp');
      var selectedRow = d.querySelector('.row.sel');
      var bandName = '';
      if (band) {
        for (var bi = 0; bi < band.childNodes.length; bi += 1) {
          if (band.childNodes[bi].nodeType === 3) bandName += band.childNodes[bi].nodeValue;
        }
      }
      var expectedBand = '', expectedCount = '', expectedBandIcon = '', bandIcon = '';
      try {
        var source = w.eval('runsRows(runs)');
        var groupOf = w.eval('runGroupKey');
        var selectedId = selectedRow && selectedRow.getAttribute('data-mockup-run');
        var selectedRun = source.filter(function (r) { return r.run_id === selectedId; })[0];
        var group = selectedRun ? groupOf(selectedRun) : '';
        var groupDef = w.eval('RUNS_GROUPS').find(function (g) { return g[0] === group; });
        expectedBand = groupDef ? groupDef[1] : '';
        expectedCount = String(source.filter(function (r) { return groupOf(r) === group; }).length);
        expectedBandIcon = groupDef ? groupDef[2] : '';
        var bandSvg = band && band.querySelector('svg');
        if (bandSvg) {
          var icons = w.eval('STATE_ICON');
          var makeIcon = w.eval('iconNode');
          for (var iconKey in icons) {
            var iconSvg = makeIcon(icons[iconKey]);
            if (iconSvg && bandSvg.outerHTML === iconSvg.outerHTML) {
              bandIcon = iconKey;
              break;
            }
          }
        }
      } catch (err) {}
      phoneDetail = {
        band: bandName.trim(),
        count: band && band.querySelector('.n') ? band.querySelector('.n').textContent : '',
        expectedBand: expectedBand,
        expectedCount: expectedCount,
        bandIcon: bandIcon,
        expectedBandIcon: expectedBandIcon,
        ticket: !!d.querySelector(".ph-h [data-mockup-action='ticket']")
      };
    }
    document.documentElement.setAttribute('data-phone-geometry', JSON.stringify({
      sideGone: sideGone,
      scrollWidth: doc.scrollWidth,
      clientWidth: doc.clientWidth,
      left: left,
      controlOff: controlOff,
      phoneDetail: phoneDetail
    }));
    document.body.innerHTML = d.body.innerHTML;
  }, 1200);
});
</script></body></html>
HTML
}

phone_geom() { # dump — decode the probe's geometry JSON
  python3 - "$1" <<'PY'
import html, re, sys
text = open(sys.argv[1], errors='replace').read()
match = re.search(r'data-phone-geometry="([^"]*)"', text)
print(html.unescape(match.group(1)) if match else '{}')
PY
}

phone_rows() { # dump name
  local dump=$1 name=$2 geom side sw cw left off
  geom=$(phone_geom "$dump")
  side=$(printf '%s' "$geom" | jq -r '.sideGone // false')
  sw=$(printf '%s' "$geom" | jq -r '.scrollWidth // -1')
  cw=$(printf '%s' "$geom" | jq -r '.clientWidth // -1')
  left=$(printf '%s' "$geom" | jq -r '.left // -1')
  off=$(printf '%s' "$geom" | jq -r '.controlOff // [] | join(",")')
  if [ "$side" = true ]; then
    row AC5 "$name has no desktop sidebar" "absent" "absent" PASS
  else
    row AC5 "$name has no desktop sidebar" "absent" "present" FAIL
  fi
  if [ "$sw" = "$cw" ] && [ "$cw" = 390 ]; then
    row AC5 "$name phone scroll width equals client width" "390 = 390" "$sw = $cw" PASS
  else
    row AC5 "$name phone scroll width equals client width" "390 = 390" "$sw = $cw" FAIL
  fi
  if awk -v x="$left" 'BEGIN { exit !(x >= 0 && x <= 16) }'; then
    row AC5 "$name painted content starts in the 16 px gutter" "left <= 16" "left=$left" PASS
  else
    row AC5 "$name painted content starts in the 16 px gutter" "left <= 16" "left=$left" FAIL
  fi
  if [ -z "$off" ]; then
    row AC5 "$name controls stay reachable inside the phone frame" "no clipped or covered controls" "none" PASS
  else
    row AC5 "$name controls stay reachable inside the phone frame" "no clipped or covered controls" "$off" FAIL
  fi
}

phone_detail_rows() { # dump — the visible phone detail header and band
  local dump=$1 geom band count wantband wantcount ticket bandicon wantbandicon
  geom=$(phone_geom "$dump")
  band=$(printf '%s' "$geom" | jq -r '.phoneDetail.band // ""')
  count=$(printf '%s' "$geom" | jq -r '.phoneDetail.count // ""')
  wantband=$(printf '%s' "$geom" | jq -r '.phoneDetail.expectedBand // ""')
  wantcount=$(printf '%s' "$geom" | jq -r '.phoneDetail.expectedCount // ""')
  bandicon=$(printf '%s' "$geom" | jq -r '.phoneDetail.bandIcon // ""')
  wantbandicon=$(printf '%s' "$geom" | jq -r '.phoneDetail.expectedBandIcon // ""')
  ticket=$(printf '%s' "$geom" | jq -r '.phoneDetail.ticket // false')
  if [ "$ticket" = true ]; then
    row AC6 "phone run detail paints the Run a ticket header button" "present" "present" PASS
  else
    row AC6 "phone run detail paints the Run a ticket header button" "present" "absent" FAIL
  fi
  if [ -n "$wantband" ] && [ "$band" = "$wantband" ] && [ "$count" = "$wantcount" ]; then
    row AC4 "phone run detail band follows the selected run" "$wantband $wantcount" "$band $count" PASS
  else
    row AC4 "phone run detail band follows the selected run" "$wantband $wantcount" "$band $count" FAIL
  fi
  if [ -n "$wantbandicon" ] && [ "$bandicon" = "$wantbandicon" ]; then
    row AC4 "phone run detail band wears its group icon" "$wantbandicon" "$bandicon" PASS
  else
    row AC4 "phone run detail band wears its group icon" "$wantbandicon" "${bandicon:-unknown}" FAIL
  fi
}

check_screen() { # name mockup stage-screen open phone
  local name=$1 mock=$2 screen=$3 open=$4 phone=$5
  local dest="$WORK/$name" url query rc out
  mkdir -p "$dest"
  if ! bash "$STAGE" render "$screen" "$dest" >/dev/null 2>"$dest/stage.err"; then
    row AC2 "$name rendered DOM matches its mockup" "settled DOM" "stage failed" FAIL
    return
  fi
  query="theme=light"
  [ -n "$open" ] && query="$query&open=$open"
  if [ "$phone" = 1 ]; then
    write_phone_probe "$dest"
    url="probe-frame.html?$query"
  else
    url="index.html?$query"
  fi
  "$DOCKER_BIN" run --rm --network=none --user 0:0 --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$dest:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size=$([ "$phone" = 1 ] && printf '500,990' || printf '1440,1043') \
    --virtual-time-budget=4000 --dump-dom "file:///work/$url" \
    >"$dest/dom.html" 2>"$dest/chromium.err"
  rc=$?
  if [ "$rc" != 0 ] || [ ! -s "$dest/dom.html" ]; then
    row AC2 "$name rendered DOM matches its mockup" "settled DOM" "chromium rc=$rc" FAIL
    return
  fi
  [ "$phone" = 1 ] && phone_rows "$dest/dom.html" "$name"
  [ "$name" = phone-run-detail ] && phone_detail_rows "$dest/dom.html"
  out=$(python3 "$WORK/structure.py" "$MOCK/$mock" "$dest/dom.html" "$name" 2>&1)
  rc=$?
  if [ "$rc" = 0 ]; then
    row AC2 "$name rendered DOM matches its mockup" "mockup landmarks" "$out" PASS
  else
    row AC2 "$name rendered DOM matches its mockup" "mockup landmarks" "$out" FAIL
  fi
}

section "AC2 — one rendered-DOM structure check per approved screen"
check_screen needs needs.html Needs '' 0
check_screen runs-list runs-list.html Runs '' 0
check_screen runs-board runs-board.html Kanban '' 0
check_screen runs-timeline runs-timeline.html Timeline '' 0
check_screen run-detail-overlay run-detail-overlay.html Detail 'run-page' 0
check_screen run-ticket-dialog run-ticket-dialog.html RunTicket 'run-ticket' 0
check_screen chat chat.html Chat '' 0
check_screen today today.html Today '' 0
check_screen phone-needs phone-needs.html PhoneNeeds '' 1
for SLOT in $CDT904_NO_MOCKUP_PHONE; do
  PHONE_SCREEN=${SLOT%%:*}
  PHONE_RENDER=${SLOT#*:}
  check_screen "$PHONE_SCREEN" phone-needs.html "$PHONE_RENDER" '' 1
done
check_screen phone-run-detail phone-run-detail.html PhoneDetail 'sheet&run=cdt-600-dogfood' 1
# These three have no approved mockup PNG; the pixel gate records eye-check
# rows. The DOM gate keeps the phone-needs shell and requires Chat's thread.

# CDT-956 widened the shared render manifest. SPEC-072 replaces the old AC9
# render lane with the DOM/pixel gates, so pin that manifest without creating
# render artifacts in this lane.
SHOTS_LIB="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS_LIB"
DESK=0; PHONE=0
while read -r OUT SCR FR SIZE OP; do
  [ -n "$OUT" ] || continue
  case "$FR" in
    phone) PHONE=$((PHONE + 1)) ;;
    *) DESK=$((DESK + 1)) ;;
  esac
done <<< "$SHOT_SET"
equals AC9 "the upstream after-set is the 18 desktop frames" "18" "$DESK"
equals AC9 "the upstream after-set is the 7 phone frames" "7" "$PHONE"
has AC9 "the upstream probe detail manifest survives" "$SHOTS_LIB" \
  'probe-detail Detail page 1440x900'
has AC9 "the upstream phone probe manifest survives" "$SHOTS_LIB" \
  'phone-probe-detail PhoneDetail phone 390x844'
has AC9 "the upstream live-row diff manifest survives" "$SHOTS_LIB" \
  'probe-detail probe-detail-1280 phone-probe-detail'

printf '\n%d passed, %d failed, 0 skipped\n' "$PASS" "$FAILS"
[ "$FAILS" = 0 ]
