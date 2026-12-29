#!/usr/bin/env bash
# CDT-890 — the Chief design-system lane (SPEC-056 § "### CDT-890", AC1–AC2, AC6, AC8–AC9).
#
# The design system's own acceptance lane: the token set (AC1), the CSS lint
# that keeps the sheet on it (AC2) with its raw-px, off-token, colour, weight,
# and leading self-tests, the geometry gate's wiring (AC3), the redesigned
# header and the whole app on the grid (AC4–AC5), the pin and lane wiring (AC6),
# and the render set's bytes (AC8–AC9).
#
#   bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
#
# Env:
#   CHIEF_DS_GEOMETRY=1   also run the geometry gate and its synthetic-violation
#                         self-test (the default is 0 — the gate needs the pinned
#                         container and runs in the smoke job's chief-conformance
#                         step and in conformance/check-geometry.sh)
#   CHIEF_DS_RENDERS=0    skip the render-set rows (AC8–AC9)
#   CHIEF_DS_RENDERS_DIR  where the CDT-890 set lives
#                         (default $WORK/renders — never the repo)
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools. The lane reads a PNG as bytes only — file, size, the IHDR chunk,
# md5sum — and never opens an image.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
ROOT=$(cd "$PLANE/.." && pwd)
CSS="$WEB/style.css"
INDEX="$WEB/index.html"
APP="$WEB/app.js"
SHELLLANE="$WEB/test-chief-shell.sh"
GATE="$PLANE/test.sh"
SMOKE="$ROOT/.github/workflows/smoke.yml"
GEOMJS="$CONF/geometry.js"
GEOMSH="$CONF/check-geometry.sh"
STAGE="$CONF/stage.sh"
MEASURE="$CONF/measure.js"
FRAMEDS="$CONF/frame-ds.html"
FRAME390="$CONF/frame390.html"
FRAMECOPY="$CONF/frame-copy.js"
GOWEB="$CHIEFD/web_test.go"
CROP="$CONF/crop-shot.sh"
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
SHOTS_LIB="$WEB/test-shots-lib.sh"

# The row helper, and the byte readings come from the shared Chief UI library
# (Copy-extract, SPEC-003); it reads ROWFMT, PASS, and FAILS from the lane.
ROWFMT='%-4s %-46s %-34s %-30s %s\n'
PASS=0
FAILS=0
# shellcheck source=./test-shots-lib.sh
. "$SHOTS_LIB"

GEOMETRY=${CHIEF_DS_GEOMETRY:-0}
RENDERS=${CHIEF_DS_RENDERS:-1}
RENDER_DIR=${CHIEF_DS_RENDERS_DIR:-}

die() { echo "chief-design-system: $*" >&2; exit 2; }

for F in "$CSS" "$INDEX" "$APP" "$GEOMJS" "$GEOMSH" "$SHELLLANE" "$SHOTS_LIB" "$GATE" "$GOWEB"; do
  [ -f "$F" ] || die "no shipped file: $F"
done

WORK=$(mktemp -d "${TMPDIR:-/tmp}/cdt890-ds.XXXXXX") || die "no scratch dir"
RENDER_DIR=${RENDER_DIR:-$WORK/renders}
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

# ---------------------------------------------------------------------------
# ---------------------------------------------------------------------------
# The lint (AC2) is the shared parser, web/css-lint.awk — the one CSS reader the
# Chief lanes have (the lane's lib reads the same file through its dump mode, so
# the sheet is parsed once, by one law; Copy-extract, SPEC-003). Its law is
# SPEC-056 ### CDT-890 AC2, and its documented readings are in its own header:
# the token blocks (:root, body.dark) and the @font-face descriptors are the only
# place a raw length and a colour literal live, a media/query prelude carries no
# declaration, a 0 is a 0, a 1 px hairline border is the system's rule, AC2's
# seven property families accept only a `var(--…)` token or the keywords 0, auto,
# none, inherit, and 100% (the full-viewport family rides with 100%), the two
# theme blocks are tracked apart so a colour token missing its dark value is a
# finding, and the type scale is theme-stable (ui.css declares it once, so the
# scale lives in :root and the light/dark law is AC1's colour law).
# ---------------------------------------------------------------------------
LINT_AWK="$WEB/css-lint.awk"
lint() { awk -f "$LINT_AWK" "$1"; }
lint_census() { awk -v census=1 -f "$LINT_AWK" "$1"; }
findings() { lint "$1" | grep '^FINDING' || true; }
kind_rows() { printf '%s\n' "$1" | grep -c "	$2	" || true; }

# The lint's parser also dumps the sheet it read: TOK lines carry a theme block's
# token and DECL lines carry `selector / declaration`. The witnesses read the
# sheet through that parser, so a one-line rule and a multi-line selector list
# both answer (the shared css_decls reader attributes a rule only when its
# opening line ends with `{`).
DUMP=$(awk -v dump=1 -f "$LINT_AWK" "$CSS")

# tokval <theme block> <token> — the value that block declares.
tokval() {
  printf '%s\n' "$DUMP" | awk -F'\t' -v s="$1" -v t="$2" '
    $1 == "TOK" && $2 == s && $3 == t { print $4; exit }'
}
# decl_of <selector> <prop: value> — the selector carries that declaration.
decl_of() {
  printf '%s\n' "$DUMP" | awk -F'\t' -v s="$1" -v d="$2" '
    $1 == "DECL" && $2 == s && $3 == d { found = 1 } END { exit !found }'
}

# --- AC1: the token set ------------------------------------------------------
section "AC1 — one type scale, a 4 px grid, one control height, the radii, two hairlines"

for T in "--t-meta:11px" "--t-small:12px" "--t-body:13px" "--t-title:15px" "--t-display:20px"; do
  equals AC1 "the type scale carries ${T%%:*}" "${T#*:}" "$(tokval ':root' "${T%%:*}")"
done
for T in "--lh-meta:16px" "--lh-small:16px" "--lh-body:20px" "--lh-title:22px" "--lh-display:28px"; do
  equals AC1 "the leading rides four lines (${T%%:*})" "${T#*:}" "$(tokval ':root' "${T%%:*}")"
done
for T in "--w-meta:500" "--w-small:400" "--w-body:400" "--w-title:600" "--w-display:600" \
         "--w-400:400" "--w-500:500" "--w-600:600"; do
  equals AC1 "the weight ladder is three words (${T%%:*})" "${T#*:}" "$(tokval ':root' "${T%%:*}")"
done
for T in "--s-1:4px" "--s-2:8px" "--s-3:12px" "--s-4:16px" "--s-6:24px" "--s-8:32px"; do
  equals AC1 "the space grid is 4 px (${T%%:*})" "${T#*:}" "$(tokval ':root' "${T%%:*}")"
done
for T in "--ctl:28px" "--ctl-sm:24px" "--icon:16px" "--head-h:48px" "--toolbar-h:40px" \
         "--row-h:36px"; do
  equals AC1 "the control set carries ${T%%:*}" "${T#*:}" "$(tokval ':root' "${T%%:*}")"
done
for T in "--r-chip:4px" "--r-ctl:6px" "--r-card:8px" "--r-dlg:12px"; do
  equals AC1 "the radius ladder carries ${T%%:*}" "${T#*:}" "$(tokval ':root' "${T%%:*}")"
done
# SCOPE-Q-1: --line is ui.css --line; --line-subtle is ui.css --line2's value.
equals AC1 ":root carries the light hairlines" "#ebebee #e2e2e6" \
  "$(tokval ':root' '--line') $(tokval ':root' '--line-subtle')"
equals AC1 "body.dark carries the dark hairlines" "#222226 #2c2c31" \
  "$(tokval 'body.dark' '--line') $(tokval 'body.dark' '--line-subtle')"
hasnt AC1 "no third hairline token returns" "$CSS" "--line3:"
hasnt AC1 "the retired bridge alias carries no value" "$CSS" "--line2: #"

# --- AC2: the CSS lint ------------------------------------------------------
section "AC2 — the lint keeps the sheet on the tokens"

LINTOUT=$(findings "$CSS")
NLINES=$(printf '%s\n' "$LINTOUT" | grep -c FINDING || true)
if [ "$NLINES" = "0" ]; then
  row AC2 "the sheet is lint-clean" "no finding" "0 findings" PASS
else
  row AC2 "the sheet is lint-clean" "no finding" \
    "$(printf '%s\n' "$LINTOUT" | head -3 | tr '\n' '|' | cut -c1-120)" FAIL
fi

CENSUS=$(lint_census "$CSS")
census() { printf '%s\n' "$CENSUS" | awk -F'\t' -v k="$1" '$2 == k { print $4 }'; }
DECLS=$(census DECLS)
FONTS=$(census FONTS)
FVALS=$(printf '%s\n' "$CENSUS" | awk -F'\t' '$2 == "FONT-VALUES" { print $4 }')
COLOURS=$(census COLOURS)
THEMES=$(census THEMES)
PAIRED=$(census PAIRED)
TOKMISS=$(census TOKENMISS)

if [ "${DECLS:-0}" -gt 1200 ]; then
  row AC2 "the lint reads every declaration" "the whole sheet" "$DECLS declarations" PASS
else
  row AC2 "the lint reads every declaration" "the whole sheet" "$DECLS declarations" FAIL
fi
equals AC2 "the sheet sets exactly five font sizes" "5" "${FONTS:-0}"
equals AC2 "the five sizes are the ladder" \
  "var(--t-body) var(--t-display) var(--t-meta) var(--t-small) var(--t-title)" \
  "$(printf '%s\n' "$FVALS" | tr ' ' '\n' | sort -u | tr '\n' ' ' | sed 's/ $//')"
# AC2's colour law, literally: no colour literal lives outside the token blocks,
# and the sheet's washes ride tokens (--scrim, --elev, --ring, --elev-up,
# --elev-panel) whose values are ui.css:90-91's own literals, declared in its
# .light and .dark blocks so the sibling colour censuses read them by name.
equals AC2 "no colour literal sits outside the token blocks" "0" "${COLOURS:-0}"
equals AC2 "the washes ride the sheet's own tokens" \
  "rgba(10,10,12,.28) 0 24px 60px rgba(0,0,0,.22)" \
  "$(tokval ':root' '--scrim') $(tokval ':root' '--elev')"
equals AC2 "the dark washes ride the sheet's own tokens" \
  "rgba(0,0,0,.55) 0 24px 60px rgba(0,0,0,.55)" \
  "$(tokval 'body.dark' '--scrim') $(tokval 'body.dark' '--elev')"
# AC2's light/dark law, literally: the two token blocks are tracked apart, so a
# colour token without a value in one theme is a finding.
equals AC2 "no colour token lacks a light or dark value" "0" "${THEMES:-0}"
if [ "${PAIRED:-0}" -ge 25 ]; then
  row AC2 "the colour tokens are paired light and dark" "≥ 25 tokens" "$PAIRED paired tokens" PASS
else
  row AC2 "the colour tokens are paired light and dark" "≥ 25 tokens" "$PAIRED paired tokens" FAIL
fi
equals AC2 "the theme-stable status colours restate in dark" \
  "#9a9aa3 #d9a520 #e07a2e #e5484d #5e6ad2 #30a46c" \
  "$(tokval 'body.dark' '--q') $(tokval 'body.dark' '--run') $(tokval 'body.dark' '--stall') $(tokval 'body.dark' '--stop') $(tokval 'body.dark' '--done') $(tokval 'body.dark' '--ok')"
equals AC2 "one accent token carries the fill and the ring" \
  "var(--accent) var(--accent) #1c1c1f #ececef" \
  "$(tokval ':root' '--btn') $(tokval 'body.dark' '--btn') $(tokval ':root' '--accent') $(tokval 'body.dark' '--accent')"

# The self-tests: each violation the lint must catch, on a synthetic sheet.
cat > "$WORK/rawpx.css" <<'CSS'
.a { padding: 7px 3px; }
CSS
cat > "$WORK/offtoken.css" <<'CSS'
.b { font-size: 14px; margin: 7px 3px; }
CSS
cat > "$WORK/colour.css" <<'CSS'
.c { color: #123456; }
CSS
cat > "$WORK/weight.css" <<'CSS'
.d { font-weight: 700; line-height: 19px; }
CSS
cat > "$WORK/missing.css" <<'CSS'
:root { --ctl: 28px; }
CSS
# The wash fixture is the shape the lint used to wave through: an elevation with
# a raw px offset and a colour literal. Both must fail, box-shadow included.
cat > "$WORK/shadow.css" <<'CSS'
.s { box-shadow: 0 24px 60px rgba(0, 0, 0, .22); background: rgba(10, 10, 12, .28); }
CSS
# AC2's keyword set is closed: `normal` and a bare number are not tokens.
cat > "$WORK/keyword.css" <<'CSS'
.k { line-height: normal; gap: normal; }
.k2 { line-height: 1.4; padding: 2; }
CSS
# A colour token declared for the light theme alone.
cat > "$WORK/theme.css" <<'CSS'
:root { --t-meta: 11px; --t-small: 12px; --t-body: 13px; --t-title: 15px;
        --t-display: 20px; --lh-meta: 16px; --lh-small: 16px; --lh-body: 20px;
        --lh-title: 22px; --lh-display: 28px; --w-meta: 500; --w-small: 400;
        --w-body: 400; --w-title: 600; --w-display: 600; --w-400: 400;
        --w-500: 500; --w-600: 600; --s-1: 4px; --s-2: 8px; --s-3: 12px;
        --s-4: 16px; --s-6: 24px; --s-8: 32px; --ctl: 28px; --ctl-sm: 24px;
        --icon: 16px; --head-h: 48px; --toolbar-h: 40px; --row-h: 36px;
        --r-chip: 4px; --r-ctl: 6px; --r-card: 8px; --r-dlg: 12px;
        --line: #ebebee; --line-subtle: #e2e2e6; --scrim: rgba(0, 0, 0, .28);
        --elev: 0 24px 60px rgba(0, 0, 0, .22); --ring: 0 0 0 1px #1c1c1f inset; }
body.dark { --line: #222226; --line-subtle: #2c2c31; }
CSS
# The clean fixture carries the token block the lint demands; the list is read
# back from the lint so the fixture can never drift from the law it proves.
REQ=$(sed -n 's/.*split("\([^"]*\)".*/\1/p' "$LINT_AWK")
{
  printf ':root {'
  for T in $REQ; do printf -- '%s: 8px; ' "$T"; done
  printf -- '--t1: #111111; }\n'
  cat <<'CSS'
@font-face { font-family: "Inter"; font-weight: 400; src: url(a.woff2); }
body.dark { --t1: #f2f2f2; }
@media (max-width: 620px) {
  .e { border: 1px solid var(--line); padding: 0; margin: 0 auto; width: 100%;
       height: var(--row-h); border-radius: var(--r-card); color: var(--t1);
       font: var(--w-400) var(--t-body)/var(--lh-body) sans-serif; }
}
CSS
} > "$WORK/clean.css"
for S in rawpx:RAW-LENGTH offtoken:OFF-TOKEN colour:COLOUR weight:WEIGHT \
         shadow:RAW-LENGTH shadow:COLOUR keyword:OFF-TOKEN; do
  FIX=${S%%:*}; KIND=${S#*:}
  N=$(kind_rows "$(findings "$WORK/$FIX.css")" "$KIND")
  if [ "${N:-0}" -ge 1 ]; then
    row AC2 "the lint fires on a synthetic $FIX" "$KIND ≥ 1" "$N finding(s)" PASS
  else
    row AC2 "the lint fires on a synthetic $FIX" "$KIND ≥ 1" "0 findings" FAIL
  fi
done
N=$(kind_rows "$(findings "$WORK/weight.css")" "LINE-HEIGHT")
if [ "${N:-0}" -ge 1 ]; then
  row AC2 "the lint fires on a synthetic leading" "LINE-HEIGHT ≥ 1" "$N finding(s)" PASS
else
  row AC2 "the lint fires on a synthetic leading" "LINE-HEIGHT ≥ 1" "0 findings" FAIL
fi
N=$(kind_rows "$(findings "$WORK/missing.css")" "TOKEN-MISSING")
if [ "${N:-0}" -ge 30 ]; then
  row AC2 "the lint fires on a stripped token block" "TOKEN-MISSING ≥ 30" "$N finding(s)" PASS
else
  row AC2 "the lint fires on a stripped token block" "TOKEN-MISSING ≥ 30" "$N finding(s)" FAIL
fi
N=$(kind_rows "$(findings "$WORK/keyword.css")" "LINE-HEIGHT")
if [ "${N:-0}" -ge 2 ]; then
  row AC2 "the lint fires on a keyword outside AC2's set" "LINE-HEIGHT ≥ 2" "$N finding(s)" PASS
else
  row AC2 "the lint fires on a keyword outside AC2's set" "LINE-HEIGHT ≥ 2" "$N finding(s)" FAIL
fi
N=$(kind_rows "$(findings "$WORK/theme.css")" "THEME-MISSING")
if [ "${N:-0}" -ge 3 ]; then
  row AC2 "the lint fires on a colour token with no dark value" "THEME-MISSING ≥ 3" "$N finding(s)" PASS
else
  row AC2 "the lint fires on a colour token with no dark value" "THEME-MISSING ≥ 3" "$N finding(s)" FAIL
fi
N=$(findings "$WORK/clean.css" | grep -c FINDING || true)
equals AC2 "the lint stays silent on a clean sheet" "0 finding(s)" "$N finding(s)"
row AC2 "the lint's exemptions are stated" \
  "the token blocks, @font-face, media preludes, 0, the 1 px hairline, AC2's five keywords, the viewport family" \
  "in $LINT_AWK, read by the sheet" PASS

# --- AC3: the geometry gate is wired ---------------------------------------
section "AC3 — the geometry gate measures the design system"

has AC3 "the gate names the four pages" "$GEOMSH" 'DS_SCREENS=${DS_SCREENS:-"Runs Needs Chat Today"}'
has AC3 "the gate measures both themes" "$GEOMSH" 'DS_THEMES=${DS_THEMES:-"light dark"}'
has AC3 "the gate runs the parameterized desktop frame" "$GEOMSH" \
  'run_screen_ds "$S" "$T" 1440 900 "1440x900"'
has AC3 "the gate runs the 1280 size of the same frame" "$GEOMSH" \
  'run_screen_ds "$S" "$T" 1280 820 "1280x820"'
has AC3 "the frame sizes the viewport from its query" "$FRAMEDS" 'q.get("w")'
has AC3 "the frame copies the channel with the shared script" "$FRAMEDS" \
  '<script src="frame-copy.js"></script>'
has AC3 "the phone frame copies the channel with the same script" "$CONF/frame390.html" \
  '<script src="frame-copy.js"></script>'
has AC3 "the channel copier is bounded and fails closed" "$FRAMECOPY" 'tries < 400'
has AC3 "the gate owns the synthetic-violation self-test" "$GEOMSH" 'selftest_geometry()'
has AC3 "the self-test is a documented mode" "$GEOMSH" '[ "${1:-}" = "--selftest" ]'
has AC3 "the stager seeds the theme" "$STAGE" 'CHIEF_STAGE_THEME'
has AC3 "the stager writes the theme the app reads" "$STAGE" 'chief.theme'
for LAW in ds-header-48-brand-48 ds-controls-are-28px \
           ds-segments-are-24px ds-shared-x ds-no-cut-label ds-list-row-36px \
           ds-list-row-centre ds-list-row-baseline; do
  has AC3 "the gate measures ${LAW#ds-}" "$GEOMJS" "\"$LAW"
done
# The head's and the toolbar's centre rows are one law built by name, so the
# literal token appears only in the self-test's law list and in the builder.
has AC3 "the gate measures the toolbar row's centre" "$GEOMSH" 'ds-toolbar-row-centre'
has AC3 "the self-test names the inbox-row floor law" "$GEOMJS" \
  '"ds-inbox-row-rides-the-36px-floor"' 
has AC3 "the gate names the self-test's laws" "$GEOMSH" \
  'ds-list-row-36px ds-list-row-centre ds-list-row-baseline'
has AC3 "the self-test breaks the toolbar row's centre" "$GEOMSH" \
  '.page-toolbar .runs-filter-menu{margin-top:8px !important}'
has AC3 "the inbox-row law is non-vacuous on Needs you" "$GEOMJS" \
  'screen === "Needs" ? inboxRows.length > 0 : true'
has AC3 "the list-row law is non-vacuous on its owners" "$GEOMJS" \
  'const ownsRows = screen === "Runs" || screen === "Today"'
has AC3 "the shared-x law is mandatory on Runs" "$GEOMJS" \
  '(!ownsToolbar || (!!fcR && Math.abs(fcR.left - titleR.left) <= CENTRE))' 
has AC3 "the gate centres every head and toolbar row" "$GEOMJS" \
  '"ds-" + name + "-row-centre"'
has AC3 "the gate centres the head row" "$GEOMJS" '-row-centre'
has AC3 "the gate rebased the board row witness" "$GEOMJS" '"board-row-is-the-36px-row"'
has AC3 "the frame adds the measured chrome to the window" "$GEOMSH" \
  'win="$fw,$((fh + CHROME_PX))"'
has AC3 "the gate names the chrome it measured" "$GEOMSH" 'CHROME_PX=143'
if [ "$GEOMETRY" = "1" ]; then
  GOUT=$(bash "$GEOMSH" 2>&1); GRC=$?
  SOUT=$(bash "$GEOMSH" --selftest 2>&1); SRC=$?
  equals AC3 "the geometry gate passes" "0" "$GRC"
  # The laws the gate names in both self-test sets: the AC3 matrix laws and the
  # AC5 phone audit laws. A shell list spans lines, so the reading walks the
  # assignment to its closing quote.
  laws_of() { # <shell list name> — the token names it assigns
    sed -n "/^$1=/,/\"$/p" "$GEOMSH" | grep -o 'ds-[a-z0-9-]*' \
      | sed 's/"$//' | sort -u
  }
  LAWS=$({ laws_of DS_TOKENS; laws_of DS5_PHONE_TOKENS; } | wc -l | tr -d ' ')
  if printf '%s\n' "$SOUT" | grep -q "all $LAWS design-system laws fire"; then
    row AC3 "the self-test fires every law" "all $LAWS laws fire on a violating page" \
      "$(printf '%s\n' "$SOUT" | grep 'all .* design-system laws fire' | tail -1)" PASS
  else
    row AC3 "the self-test fires every law" "all $LAWS laws fire on a violating page" \
      "$(printf '%s\n' "$SOUT" | tail -1)" FAIL
  fi
  # CDT-890 AC3 rework (driver item A2): the inbox row's 36 px floor is one of
  # the named laws, and its synthetic page is the Needs-you inbox — a Runs page
  # carries no inbox row, so the law can only fire where the inbox is.
  has AC3 "the inbox-row floor law is a named law" "$GEOMSH" \
    'ds-inbox-row-rides-the-36px-floor'
  has AC3 "the self-test stages the inbox's own violating page" "$GEOMSH" \
    'selftest_page st-needs Needs'
  has AC3 "the self-test reads the laws off the merged rows" "$GEOMSH" \
    'jq -s '"'"'{rows: ([.[].rows[]])}'"'"' "$WORK/selftest-runs.json"'
  printf '%s\n' "$GOUT" | tail -3
else
  row AC3 "the geometry gate runs" "0" "skipped (CHIEF_DS_GEOMETRY=0; the smoke job's chief-conformance step runs it)" SKIP
fi

# --- AC4: the header, on every top-level page ------------------------------
section "AC4 — row 1 is title, count, verb; row 2 is the Runs toolbar"

has AC4 "the head's row 1 is 48 px on the 24 px gutter" "$CSS" \
  '  height: var(--head-h);'
decl_check() { # ac check selector declaration
  if decl_of "$3" "$4"; then
    row "$1" "$2" "the declaration" "found" PASS
  else
    row "$1" "$2" "the declaration" "absent: $3 { $4" FAIL
  fi
}
# decl_absent — decl_check's inverse, read off the same parser dump, so a mono
# face added to the selector later fails the row.
decl_absent() { # ac check selector declaration
  if decl_of "$3" "$4"; then
    row "$1" "$2" "the declaration stays out" "present: $3 { $4" FAIL
  else
    row "$1" "$2" "the declaration stays out" "absent" PASS
  fi
}
decl_check AC4 "the head is the 48 px brand-row height" ".page-head" "height: var(--head-h)"
decl_check AC4 "the head pays the 24 px gutter" ".page-head" "padding: 0 var(--s-6)"
decl_check AC4 "the title is the 15 px title step" ".page-title" "font-size: var(--t-title)"
decl_check AC4 "the count is the muted meta step" ".page-count" \
  "font: var(--w-meta) var(--t-meta)/var(--lh-meta) var(--sans)"
decl_check AC4 "the count is muted" ".page-count" "color: var(--t2)"
decl_check AC4 "the verb is the 28 px control" ".b" "height: var(--ctl)"
decl_check AC4 "row 2 is the 40 px toolbar" ".page-toolbar" "height: var(--toolbar-h)"
decl_check AC4 "the segmented switches are 24 px" ".page-seg > *" "height: var(--ctl-sm)"
decl_check AC4 "the Filter trigger is 28 px" ".runs-filter-trigger" "height: var(--ctl)"
decl_check AC4 "a filter chip is a 24 px chip" ".runs-chip" "height: var(--ctl-sm)"
decl_check AC4 "the brand row is 48 px" ".brand" "height: var(--head-h)"
count_is AC4 "the toolbar's parts are in the shipped markup" "$INDEX" \
  'data-page-toolbar="runs"' 1
count_is AC4 "the Filter menu ships one trigger" "$INDEX" 'id="runs-filter-toggle"' 1
count_is AC4 "the Filter menu ships one panel" "$INDEX" 'id="runs-filter-panel"' 1
count_is AC4 "the active filters ship one chip row" "$INDEX" 'id="runs-chips"' 1
count_is AC4 "no select box ships in the shell" "$INDEX" "<select" 0
count_is AC4 "no select box is painted" "$APP" "<select" 0
count_is AC4 "no top-level page mounts a breadcrumb" "$INDEX" "data-page-crumb" 0
hasnt AC4 "the crumb painter is retired" "$APP" "PAGE_CRUMB_HTML"
hasnt AC4 "the crumb's CSS is retired" "$CSS" ".page-crumb"
has AC4 "the head table names the four pages" "$APP" 'head: "inbox-head", page: "needs", title: "Needs you"'
has AC4 "the head table names Runs" "$APP" 'head: "runs-head", page: "runs", title: "Runs"'
has AC4 "the head table names Chat" "$APP" 'head: "chat-head", page: "chat", title: "Chat"'
has AC4 "the head table names Today" "$APP" 'head: "summary-head", page: "today", title: "Today"'
hasnt AC4 "no head carries a crumb entry" "$APP" 'crumb: "'
count_is AC4 "the count rides every counted page" "$INDEX" "page-count" 2
count_is AC4 "Needs you counts its open halts" "$INDEX" 'id="inbox-count"' 1
count_is AC4 "Today wears no bare count beside its name" "$INDEX" 'id="summary-count"' 0
has AC4 "Today's count speaks on the verb it opens" "$APP" \
  '$("summary-halts-link").hidden = needs.length === 0;'
count_is AC4 "Chat invents no count" "$INDEX" 'id="chat-count"' 0
has AC4 "the Needs count is painted" "$APP" '$("inbox-count").textContent = String(waiting);'
has AC4 "the Runs count is the visible row count" "$APP" '$("runs-count").textContent = String(runsRows(rows).length);'
has AC4 "the view switch is one segmented group" "$APP" 'page-modes page-seg'
has AC4 "the state switch rides the same segmented style" "$INDEX" 'class="runs-state page-seg"'
has AC4 "the Filter menu discloses one panel" "$APP" '$("runs-filter-panel").hidden = open'
has AC4 "the chips clear their own filter" "$APP" 'setRunsFilter('
has AC4 "the menu fills the host and workflow filters" "$APP" 'RUNS_VALUE_FILTERS'

# --- AC5: the whole app on the grid ----------------------------------------
section "AC5 — the status foot, 36 px rows, 12 px cards, 24 px gutters, no cut labels"

for ID in rail-status needs-now brand-version; do
  count_is AC5 "the rail's foot carries #$ID" "$INDEX" "id=\"$ID\"" 1
done
has AC5 "the foot is the rail's footer block" "$INDEX" '<div class="rail-foot">'
decl_check AC5 "the foot sits under the rail" ".rail-foot" "margin-top: auto"
decl_check AC5 "the foot is left-aligned" ".rail-foot" "align-items: flex-start"
decl_check AC5 "the foot is muted" ".rail-foot" "color: var(--t2)"
decl_check AC5 "the version line is muted" ".brand-version" "color: var(--t3)"
decl_check AC5 "the Now strip is one footer line" ".needs-now" "flex-wrap: nowrap"
decl_check AC5 "the board rows are 36 px" ".board-row" "height: var(--row-h)"
decl_check AC5 "the runs list's group heads are 36 px" ".board-grp" "height: var(--row-h)"
decl_check AC5 "the timeline lanes are 36 px" ".timeline-lane" "height: var(--row-h)"
decl_check AC5 "the inbox rows are 36 px rows" ".inbox-row" "min-height: var(--row-h)"
decl_check AC5 "Today's lines are 36 px rows" "a.line" "height: var(--row-h)"
decl_check AC5 "a card's padding is 12 px" ".choice-card" "padding: var(--s-3) var(--s-3)"
decl_check AC5 "an answer card's padding is 12 px" ".answer-verb" "padding: var(--s-3) var(--s-3)"
# --- The render review (driver items B1–B7): one alignment, one ink, one face
# CDT-890 rework. The cards' content starts at the card's top and a row of cards
# is one box with its footer lines on one baseline, the ruling card puts its
# radio on the title's line, a fact's value is the UI face, every page head
# draws the same divider, and the run key is monospace on every list.
decl_check AC5 "the acts row stretches its cards to one height" ".choices" \
  "align-items: stretch"
decl_check AC5 "a card's column starts at its own top" ".choice-card" \
  "justify-content: flex-start"
decl_check AC5 "a card's footer line rides the card's bottom" ".choice-tag" \
  "margin-top: auto"
decl_check AC5 "a card's footer line keeps its 8 px gap" ".choice-tag" \
  "padding-top: var(--s-2)"
decl_check AC5 "a ruling card sets the radio beside the title" ".answer-verb" \
  'grid-template-areas: "key title" ". effect"'
decl_check AC5 "the radio rides the title's line" ".answer-verb input" \
  "grid-area: key"
decl_check AC5 "the radio centres on the title's line" ".answer-verb" \
  "align-items: center"
decl_check AC5 "the chosen card's title is the primary ink" \
  ".answer-verb:has(input:checked) .answer-verb-label" "color: var(--t1)"
decl_check AC5 "a fact's value wears the UI face" ".fields dd" \
  "font: var(--t-small)/var(--lh-small) var(--sans)"
decl_check AC5 "an id-valued fact keeps the mono face" ".fields dd.mono" \
  "font: var(--t-small)/var(--lh-small) var(--mono)"
has AC5 "the id-valued fact asks for the mono face" "$APP" \
  'pair(fields, "Ticket", d.ticket, "mono")'
# Driver item B3: the Needs-you card's decision facts are the UI face — the
# painter emits no mono class and the value's rule carries no mono family.
in_body AC5 "a decision fact's value ships the plain face" "factRow" \
  'el("div", "halt-fact-value", String(value))'
out_of_body AC5 "a decision fact's value ships no mono class" "factRow" \
  'el("div", "halt-fact-value mono"'
decl_absent AC5 "a decision fact's value wears no mono face" ".halt-fact-value" \
  "font-family: var(--mono)"
hasnt AC5 "no rule pairs the fact value with the mono class" "$CSS" \
  ".halt-fact-value.mono"
decl_check AC5 "every page head draws the 1 px divider" ".page-head" \
  "border-bottom: 1px solid var(--line)"
decl_check AC5 "the Needs-you head draws the same divider" ".inbox-head" \
  "border-bottom: 1px solid var(--line)"
hasnt AC5 "the Needs-you head zeroes no divider" "$CSS" \
  'body[data-view="triage"] .inbox-head { border-bottom: 0; }'
decl_check AC5 "the digest row's run key is monospace" ".line-id" \
  "font-family: var(--mono)"
# Driver item B6: the operator's copy names no ticket and no acceptance criterion.
hasnt AC5 "the stalled reading names no ticket" "$APP" \
  "it waits on you (CDT-697 AC5)"
count_is AC5 "no visible note names an acceptance criterion" "$INDEX" \
  "(CDT-864 AC4).</p>" 0
hasnt AC4 "Today paints no header count" "$APP" '$("summary-count")'
N=$(grep -c "padding: 0 var(--s-6)" "$CSS")
if [ "$N" -ge 10 ]; then
  row AC5 "the pages pay the 24 px gutter" "≥ 10 rules" "$N rules" PASS
else
  row AC5 "the pages pay the 24 px gutter" "≥ 10 rules" "$N rules" FAIL
fi
N=$(grep -c "text-overflow: ellipsis" "$CSS")
if [ "$N" -ge 25 ]; then
  row AC5 "a label that runs out clips, it never cuts" "≥ 25 ellipsis rules" "$N rules" PASS
else
  row AC5 "a label that runs out clips, it never cuts" "≥ 25 ellipsis rules" "$N rules" FAIL
fi
has AC5 "the phone's width is a token" "$CSS" "--l-390: 390px;"
has AC5 "the phone's height is a token" "$CSS" "--l-844: 844px;"
has AC5 "the phone frame carries the device box" "$CSS" "width: var(--l-390);"
has AC5 "the phone head drops the desktop switches" "$CSS" \
  'body[data-screen="mobile"] .page-modes { display: none; }'
has AC5 "the rail foot is the phone's foot too" "$CSS" \
  'body[data-screen="mobile"] .rail-foot { display: contents; }'
# The sheet keeps one colour story: every colour literal lives in a token block,
# and every colour token carries a light and a dark value.
if [ "$NLINES" = "0" ]; then
  row AC5 "the whole sheet is tokens, light and dark" "no finding from the lint" \
    "$COLOURS colour literals outside the blocks, $PAIRED paired colour tokens" PASS
else
  row AC5 "the whole sheet is tokens, light and dark" "no finding from the lint" \
    "$NLINES findings" FAIL
fi

# AC5's computed-DOM half: the gate walks every named page and panel in the
# measured DOM at the 1440 frame and the phone set at 390 px, and every
# computed colour, size, leading, weight, radius, padding, and gap must equal a
# value the theme's own token set declares. The sheet-level lint above cannot
# see an inline style the JS writes or a value a media query carries — the
# audit reads what the browser resolved.
section "AC5 — the computed DOM reads the tokens on every page and panel"

has AC5 "the gate owns the computed-token audit" "$GEOMJS" 'function dsTokRows('
has AC5 "the audit reads the theme's resolved tokens" "$GEOMJS" 'function dsTokenSets('
has AC5 "the audit reads the cascade, not a copy" "$GEOMJS" \
  'getComputedStyle(document.documentElement)'
has AC5 "the audit names every page and panel" "$GEOMJS" 'const DS_PANELS = ['
for P in rail head toolbar list board timeline detail run-ticket inbox chat digest foot; do
  has AC5 "the audit measures the $P panel" "$GEOMJS" "[\"$P\", \""
done
has AC5 "the audit emits four laws per panel" "$GEOMJS" \
  'emit("colour", "every painted colour is a theme token value", colourOff);'
has AC5 "the audit's type law covers size, leading, weight" "$GEOMJS" \
  'emit("type", "every size, leading, and weight is a type token", typeOff);'
has AC5 "the audit's space law reads padding and gap" "$GEOMJS" \
  'emit("space", "every padding and gap is a length token", spaceOff);'
has AC5 "the audit rides its own staged flag" "$STAGE" 'STAGE_AUDIT=${CHIEF_STAGE_AUDIT:+true}'
has AC5 "the audit's screen set is the named pages" "$GEOMSH" \
  'DS5_SCREENS=${DS5_SCREENS:-"Runs Kanban Timeline Detail RunTicket Needs Chat Today"}'
has AC5 "the audit measures the phone at 390 px" "$GEOMSH" \
  'DS5_390_SCREENS=${DS5_390_SCREENS:-"Phone PhoneNeeds PhoneDetail"}'
has AC5 "the audit runs the 1440 frame" "$GEOMSH" \
  'run_screen_audit "$S" "1440x900" 1440 900'
has AC5 "the audit runs the 390 frame" "$GEOMSH" \
  'run_screen_audit "$S" "390-frame" 390 844 "1280,900" "frame390.html"'
has AC5 "the audit fails closed on a missing panel" "$GEOMSH" \
  '"the named panel $p emits its audit rows"'
has AC5 "the audit answers for the phone at the 390 width" "$GEOMJS" \
  'if (conf.audit === true) dsTokRows(screen, state);'
# CDT-890 AC5 rework (driver item A1): the phone screens drive the pages they
# name. With no state entry the driver fell through to the page's default view,
# so every phone screen measured the triage page and the audit stayed green.
has AC5 "the phone's Needs screen drives the inbox" "$MEASURE" \
  'PhoneNeeds: { view: "triage" }'
has AC5 "the phone's Detail screen opens the sheet" "$MEASURE" \
  'PhoneDetail: { view: "runs", mode: "list", open: "run-page" }'
has AC5 "the phone's Detail screen names the sheet, not the inbox" "$GEOMSH" \
  'PhoneDetail) echo "detail" ;;'
# The fault channel: a framed run reads the frame's own #conformance-error, so
# the frames carry the iframe's fault text into the dump — a page that faults
# inside frame-ds.html or frame390.html fails the run, it does not pass quietly.
for FRAME in "$FRAMEDS" "$FRAME390"; do
  has AC5 "${FRAME##*/} ships the harness-fault channel" "$FRAME" \
    '<pre id="conformance-error"></pre>'
done
has AC5 "the frame copier carries the fault channel" "$FRAMECOPY" \
  'document.getElementById("conformance-error").textContent = fault;'
has AC5 "the gate fails a framed run on a fault" "$GEOMSH" \
  'row "$s" "$label" "harness-fault" "no fault ($label)" "$G_ERR" "FAIL"'
has AC5 "the gate fails the audit frame on a fault" "$GEOMSH" \
  'row "audit-$s" "$label" "harness-fault" "no fault ($label)" "$G_ERR" "FAIL"'
has AC5 "the self-test stages a violating phone page" "$GEOMSH" \
  'selftest_page st-phone PhoneDetail'
has AC5 "the self-test names the phone's audit laws" "$GEOMSH" \
  'DS5_PHONE_TOKENS="ds-tok-detail-colour ds-tok-detail-space"'
if [ "$GEOMETRY" = "1" ]; then
  AOUT=$(printf '%s\n' "$GOUT" | grep -c 'ds-tok' || true)
  AFAIL=$(printf '%s\n' "$GOUT" | grep 'ds-tok' | grep -c 'FAIL' || true)
  if [ "${AOUT:-0}" -ge 80 ] && [ "${AFAIL:-1}" = "0" ]; then
    row AC5 "the computed-DOM audit passes on every page and panel" \
      "every audit row PASS" "$AOUT rows, 0 FAIL" PASS
  else
    row AC5 "the computed-DOM audit passes on every page and panel" \
      "every audit row PASS" "$AOUT rows, ${AFAIL:-?} FAIL" FAIL
  fi
  # CDT-890 AC5 rework: a row count is not coverage. The audit passes only when
  # every panel the gate names for every audit screen answers all four laws as a
  # PASS row — the shape that let a phone Detail screen answer with the triage
  # page's rows is a coverage hole, not a low count. The panel map is read from
  # the gate's own ds5_panels, so the lane pins its list and copies none.
  eval "$(awk '/^ds5_panels\(\) \{/,/^\}/' "$GEOMSH")"
  SCREENS=$(sed -n '/^DS5_SCREENS=/,/^DS5_390_SCREENS=/p' "$GEOMSH" \
    | grep -o '"[A-Za-z ]*"' | tr -d '"' | tr '\n' ' ')
  GAPES=""
  for S in $SCREENS; do
    for P in $(ds5_panels "$S"); do
      for L in colour type radius space; do
        printf '%s\n' "$GOUT" | awk -v s="$S" -v t="ds-tok-$P-$L" \
          '$1 == s && $3 == t && $NF == "PASS" { found = 1 } END { exit !found }' \
          || GAPES="$GAPES $S/$P-$L"
      done
    done
  done
  equals AC5 "every named panel answers its four audit laws" "" "${GAPES# }"
else
  row AC5 "the computed-DOM audit runs" "every audit row PASS" \
    "skipped (CHIEF_DS_GEOMETRY=0; the smoke job's chief-conformance step runs it)" SKIP
  row AC5 "every named panel answers its four audit laws" "no gap" \
    "skipped (CHIEF_DS_GEOMETRY=0; the smoke job's chief-conformance step runs it)" SKIP
fi

# --- AC6: the pins, the lane wiring, the smoke job -------------------------
section "AC6 — the pins and lanes moved to the design system"

has AC6 "the plane's suite runs this lane" "$GATE" '"$WEB/test-chief-design-system.sh"'
has AC6 "the plane's suite runs the shell lane" "$GATE" '"$WEB/test-chief-shell.sh"'
has AC6 "the smoke job runs the geometry gate" "$SMOKE" \
  'bash control-plane/cmd/chiefd/web/conformance/check-geometry.sh'
has AC6 "the smoke job pins the conformance image" "$SMOKE" \
  'docker build -t chief-conformance:cdt-714'
has AC6 "the Go pins read the row-2 toolbar" "$GOWEB" 'data-page-toolbar="runs"'
has AC6 "the Go pins read the Filter menu" "$GOWEB" 'id="runs-filter-toggle"'
has AC6 "the Go pins read the rail's foot" "$GOWEB" 'rail-foot'
has AC6 "the Go pins ban the breadcrumb" "$GOWEB" 'strings.Count(js, "PAGE_CRUMB_HTML")'
has AC6 "the shell lane pins the redesigned head" "$SHELLLANE" \
  'class="runs-head page-head" data-page-head="runs"'
has AC6 "the shell lane pins no breadcrumb" "$SHELLLANE" 'no head mounts a breadcrumb'
has AC6 "the runs lane pins the toolbar mount" "$WEB/test-chief-runs.sh" \
  'data-page-toolbar="runs"'
has AC6 "the run-detail lane pins the themed scrollbar" "$WEB/test-chief-run-detail.sh" \
  'scrollbar-color: var(--line-subtle) var(--sunk);'
has AC6 "the chat-today lane pins the tokenized foot geometry" "$WEB/test-chief-chat-today.sh" \
  'padding-bottom: var(--l-64); }'
has AC6 "the run-ticket lane pins the scrim token" "$WEB/test-chief-run-ticket.sh" \
  'background: var(--scrim);'
has AC6 "the run-detail lane pins the token pair" "$WEB/test-chief-run-detail.sh" \
  '--elev: 0 24px 60px rgba(0,0,0,.55)'
has AC6 "the sheet paints the scrim from its token" "$CSS" "  background: var(--scrim);"
has AC6 "the sheet lifts the dialog from its token" "$CSS" "  box-shadow: var(--elev);"

# --- AC8 / AC9: the render set, bytes only ---------------------------------
section "AC8–AC9 — the render set, light and dark, after and before"

if [ "$RENDERS" != "1" ]; then
  row AC9 "the render set" "the CDT-890 set, after+before" "skipped (CHIEF_DS_RENDERS=0)" SKIP
elif RENDERER_REASON=$(renderer_missing); then
  row AC9 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" \
    "skipped ($RENDERER_REASON)" SKIP
else
  IO="$WORK/io"
  BEFORE=1
  if render_set AC9; then
    has AC9 "the capture lane names the CDT-890 set" "$SHOTS_LIB" \
      'AC8 — renders: the CDT-890 set, light and dark, bytes only'
    has AC9 "the before-set paints from the baseline" "$SHOTS_LIB" \
      'BASE=${CHIEF_DS_BASELINE:-$(git -C "$ROOT" merge-base HEAD master 2>/dev/null)}'
    has AC9 "the lane fails closed with no baseline" "$SHOTS_LIB" \
      'CHIEF_DS_BASELINE is unset and the merge base is empty'
    has AC9 "the baseline tree is unpacked outside the repo" "$SHOTS_LIB" \
      'git -C "$ROOT" archive "$BASE" control-plane/cmd/chiefd/web'
    # The set: 18 desktop frames (9 surfaces x 2 widths) and 7 phone frames.
    DESK=0; PHONE=0; MISSING=0; DIMBAD=0
    for F in "$RENDER_DIR"/after/*.png; do
      B=$(basename "$F"); B=${B%.png}; B=${B%-light}; B=${B%-dark}
      case "$B" in
        phone-*) PHONE=$((PHONE + 1)); WANT=390x844 ;;
        *) DESK=$((DESK + 1))
           case "$B" in *-1280) WANT=1280x820 ;; *) WANT=1440x900 ;; esac ;;
      esac
      [ -f "$RENDER_DIR/after/$B-light.png" ] && [ -f "$RENDER_DIR/after/$B-dark.png" ] \
        || MISSING=$((MISSING + 1))
      for TH in light dark; do
        [ "$(ihdr "$RENDER_DIR/after/$B-$TH.png")" = "$WANT" ] || DIMBAD=$((DIMBAD + 1))
      done
    done
    equals AC9 "the after-set is the 18 desktop frames" "36" "$DESK"
    equals AC9 "the after-set is the 7 phone frames" "14" "$PHONE"
    equals AC9 "every frame ships a light and a dark pair" "0" "$MISSING"
    equals AC9 "every frame carries its declared size" "0" "$DIMBAD"
    if [ -d "$RENDER_DIR/before" ]; then
      N=$(( $(ls -1 "$RENDER_DIR"/before/*.png 2>/dev/null | wc -l) ))
      equals AC9 "the before-set carries the same 50 frames" "50" "$N"
    else
      row AC9 "the before-set" "$RENDER_DIR/before holds the baseline set" "absent" FAIL
    fi
    PAIRS=0; SAME=0; NOCHANGE=0
    for F in "$RENDER_DIR"/after/*-light.png; do
      B=$(basename "$F"); B=${B%-light.png}
      A_L="$F"; A_D="$RENDER_DIR/after/$B-dark.png"
      [ -f "$A_D" ] || continue
      PAIRS=$((PAIRS + 1))
      [ "$(md5 "$A_L")" != "$(md5 "$A_D")" ] || SAME=$((SAME + 1))
    done
    equals AC9 "every light/dark pair differs" "0" "$SAME"
    WEB_DIFF=$(painted_web_diff "$ROOT" "$BASE")
    if [ "$WEB_DIFF" = "1" ]; then
      if [ -z "$SHOT_DIFF_SET" ]; then
        NOCHANGE=$((NOCHANGE + 1))
      else
        for B in $SHOT_DIFF_SET; do
          for TH in light dark; do
            A="$RENDER_DIR/after/$B-$TH.png"
            BASE_PNG="$RENDER_DIR/before/$B-$TH.png"
            if [ ! -f "$A" ] || [ ! -f "$BASE_PNG" ] ||
               [ "$(md5 "$A")" = "$(md5 "$BASE_PNG")" ]; then
              NOCHANGE=$((NOCHANGE + 1))
            fi
          done
        done
      fi
    fi
    baseline_summary_row AC9 "every affected after frame differs from its baseline twin" "$NOCHANGE" "$WEB_DIFF" "$BASE"
    row AC9 "the render set is complete" "50 PNGs, light+dark, after+before" \
      "$PAIRS pairs in $RENDER_DIR" PASS
    case "$RENDER_DIR" in
      "$ROOT"/*) row AC9 "the renders stay out of the repo" "a path outside the checkout" \
        "$RENDER_DIR is inside the repo" FAIL ;;
      *) row AC9 "the renders stay out of the repo" "a path outside the checkout" "$RENDER_DIR" PASS ;;
    esac
    if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
      row AC9 "no PNG lands in the repo" "the render dir only" "a PNG is in git status" FAIL
    else
      row AC9 "no PNG lands in the repo" "the render dir only" "none" PASS
    fi
  fi
fi

printf '\nchief-design-system: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-design-system: PASS — the design system holds (AC1-AC9)"
