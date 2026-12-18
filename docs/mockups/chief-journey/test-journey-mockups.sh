#!/usr/bin/env bash
# test-journey-mockups.sh — SPEC-056 (CDT-865) AC1–AC11 for
# docs/mockups/chief-journey/. Deterministic: it reads the committed files only,
# writes nothing outside "${TMPDIR:-/tmp}", and starts no container and no
# network call.
#
# The suite proves structure, the token palette, and the render path. It never
# proves the look: the visual review and the operator approval are the human
# gate (SPEC-056 AC13).
#
# One carve-out, stated in full (SPEC-056 AC3/AC4/AC10, Validation section):
# the PNG presence and IHDR-size rows run ONLY when the sanctioned renderer is
# available on this host — `docker` plus the pinned chief-conformance:cdt-714
# image. When the renderer is absent, those rows report SKIP and the suite
# proves their substitutes: the committed HTML is complete, render.sh names the
# sanctioned renderer and no other, and index.html names every expected PNG
# path. The renderer is never substituted and a PNG is never fabricated.
#
# Exit 0 = every row PASS or SKIP; any FAIL exits 1.
set -uo pipefail

PROG="test-journey-mockups.sh"
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null || echo "")
JOURNEY="$HERE/JOURNEY.md"
CSS="$HERE/../chief-linear/ui.css"
WORK="${TMPDIR:-/tmp}/chief-journey-test.$$"
mkdir -p "$WORK"
trap 'rm -rf "$WORK"' EXIT INT TERM

PASS=0; FAILS=0; SKIPS=0
ok()   { PASS=$((PASS+1)); printf 'PASS %s\n' "$*"; }
bad()  { FAILS=$((FAILS+1)); printf 'FAIL %s\n' "$*"; }
skip() { SKIPS=$((SKIPS+1)); printf 'SKIP %s (sanctioned renderer absent — docker / chief-conformance:cdt-714)\n' "$*"; }

DESKTOP="needs runs-list runs-board runs-timeline run-detail-panel run-detail-overlay run-ticket-bar run-ticket-dialog chat today"
PHONE="phone-needs phone-run-detail"
ALL="$DESKTOP $PHONE"
# AC6: the mockups allowed to carry the runs-list region marker.
RUNS_MOCKUPS="runs-list runs-board runs-timeline run-detail-panel run-detail-overlay run-ticket-bar phone-run-detail"
ROUTES="/today /needs /runs /board /timeline /chat /console /route /runs/<id>"
CHILDREN="CDT-847 CDT-842 CDT-839 CDT-817"

[ -f "$JOURNEY" ] || { bad "AC1: no JOURNEY.md at $JOURNEY"; }
[ -f "$CSS" ]     || { bad "AC8: no design system at $CSS"; }

# renderer availability (no container is started here — a probe only)
RENDERER=available
command -v docker >/dev/null 2>&1 || RENDERER=absent
if [ "$RENDERER" = available ]; then
  docker image inspect chief-conformance:cdt-714 >/dev/null 2>&1 || RENDERER=absent
fi

ihdr() { # ihdr <png> -> "WxH" straight from the IHDR chunk (no image tool)
  od -An -tu1 -N24 "$1" 2>/dev/null | tr -s ' \n' ' ' \
    | awk '{print $17*16777216+$18*65536+$19*256+$20 "x" $21*16777216+$22*65536+$23*256+$24}'
}

journey_has() { # journey_has <label> <regex>   (line-anchored rows)
  if grep -Eq -- "$2" "$JOURNEY" 2>/dev/null; then ok "$1"; else bad "$1"; fi
}
journey_says() { # journey_says <label> <phrase>  (whitespace-insensitive: markdown wraps)
  if tr -s '\n\t ' ' ' < "$JOURNEY" 2>/dev/null | grep -qF -- "$2"; then ok "$1"; else bad "$1"; fi
}

html_of() { printf '%s/%s.html\n' "$HERE" "$1"; }
mock_has() { # mock_has <name> <label> <regex>
  if grep -Eq -- "$3" "$(html_of "$1")" 2>/dev/null; then ok "$2"; else bad "$2"; fi
}

# ---------------------------------------------------------------- AC1 journeys
for j in "Journey 1 — Answer a question a run cannot settle" \
         "Journey 2 — Start new work" \
         "Journey 3 — Check on a running run" \
         "Journey 4 — Review the day"; do
  journey_has "AC1: JOURNEY.md documents the journey '$j'" "^### ${j}\$"
done
journey_has "AC1: JOURNEY.md states the navigation model (page list)" '^## 1\. The page set .*navigation model'
journey_has "AC1: every journey names its start page" '^Start page: '
journey_has "AC1: the model states where every click goes" '^## 3\. Every click destination'
journey_has "AC1: the model states how to get back" '^## 4\. The in-place rule'
journey_has "AC1: departures from CDT-864 are listed with reasons" '^## 7\. Departures from the CDT-864 proposal'
# each journey block must name a start page and at least one way back
for j in 1 2 3 4; do
  blk=$(awk -v n="^### Journey $j " '
    $0 ~ n {on=1}
    on && /^### Journey [2-4] / && $0 !~ n {exit}
    on && /^## / && $0 !~ n {exit}
    on {print}
  ' "$JOURNEY" 2>/dev/null)
  case "$blk" in
    *"Start page:"*) ok "AC1: journey $j names its start page" ;;
    *) bad "AC1: journey $j names no start page" ;;
  esac
  case "$blk" in
    *"Ways back"*|*"the panel's breadcrumb"*|*"Close"*) ok "AC1: journey $j states a way back" ;;
    *) bad "AC1: journey $j states no way back" ;;
  esac
done
dep=$(awk '/^## 7\. Departures/,/^## 8\./' "$JOURNEY" 2>/dev/null | grep -c '^| [0-9]')
if [ "${dep:-0}" -ge 5 ]; then
  ok "AC1: $dep departures from the CDT-864 proposal, each with a reason column"
else
  bad "AC1: only ${dep:-0} departure rows (expected at least 5)"
fi

# ------------------------------------------------------------- AC2 fate table
if [ -f "$JOURNEY" ]; then
  TABLE=$(awk '/^## 5\. Fate table/,/^## 6\./' "$JOURNEY" 2>/dev/null)
  for r in $ROUTES; do
    row=$(printf '%s\n' "$TABLE" | grep "^| \`$r\` |" | head -1)
    fate=$(printf '%s' "$row" | awk -F'|' '{gsub(/^ +| +$/,"",$3); print $3}')
    case "$fate" in
      "") bad "AC2: no fate-table row for $r" ;;
      stays|"merges into Runs"|"view mode of Runs"|"panel on Runs"|"panel on any page")
        ok "AC2: $r has a legal fate ($fate)" ;;
      *) bad "AC2: $r has an illegal fate: '$fate'" ;;
    esac
  done
  stays=$(printf '%s\n' "$TABLE" | grep -c '^| `/runs` | stays |')
  [ "$stays" = 1 ] && ok "AC2: /runs is the single route whose fate keeps the runs list" \
                   || bad "AC2: /runs must be the only route that stays as the runs list (rows: ${stays:-0})"
  printf '%s\n' "$TABLE" | grep -q '^| `/console` | merges into Runs' \
    && ok "AC2: /console merges into Runs" || bad "AC2: /console does not merge into Runs"
  printf '%s\n' "$TABLE" | grep -Eq '^| `/board` | view mode of Runs' \
    && ok "AC2: /board is a view mode of Runs" || bad "AC2: /board is not a view mode of Runs"
  printf '%s\n' "$TABLE" | grep -Eq '^| `/timeline` | view mode of Runs' \
    && ok "AC2: /timeline is a view mode of Runs" || bad "AC2: /timeline is not a view mode of Runs"
  for c in $CHILDREN; do
    row=$(printf '%s\n' "$TABLE" | grep "^| \`$c\` |" | head -1)
    case "$row" in
      "") row=$(grep "^| $c |" "$JOURNEY" | head -1) ;;
    esac
    fate=$(printf '%s' "$row" | awk -F'|' '{gsub(/^ +| +$/,"",$4); print $4}')
    case "$fate" in
      "folded into a page: "*|"dropped: "*) ok "AC2: $c maps to a fate ($fate)" ;;
      *) bad "AC2: $c has no legal fate (got: '${fate:-none}')" ;;
    esac
  done
fi

# ----------------------------------------- AC3/AC4 sources, PNGs, and geometry
png_rows() { # png_rows <name> <w> <h> <label-tag>
  name=$1; w=$2; h=$3; tag=$4
  if [ ! -f "$HERE/$name.html" ]; then bad "$tag: $name.html is missing"; return; fi
  grep -q 'href="../chief-linear/ui.css"' "$HERE/$name.html" \
    && ok "$tag: $name.html links ../chief-linear/ui.css" \
    || bad "$tag: $name.html does not link ../chief-linear/ui.css"
  for th in light dark; do
    p="$HERE/$name-$th.png"
    if [ "$RENDERER" = absent ] && [ ! -f "$p" ]; then
      skip "$tag: $name-$th.png presence and size"
      continue
    fi
    if [ ! -f "$p" ]; then bad "$tag: $name-$th.png is missing"; continue; fi
    got=$(ihdr "$p")
    if [ "$got" = "${w}x${h}" ]; then ok "$tag: $name-$th.png is ${w}x${h}"; else bad "$tag: $name-$th.png is $got, expected ${w}x${h}"; fi
  done
}
for m in $DESKTOP; do png_rows "$m" 1440 900 "AC3"; done
for m in $PHONE;   do png_rows "$m" 390  844 "AC4"; done

# AC3 content of the run-detail panel, its tabs, actions, and Close
mock_has run-detail-panel "AC3: the run detail opens over the visible Runs list" 'data-region="runs-list"'
mock_has run-detail-panel "AC3: the run detail panel carries all five tabs" 'data-region="run-detail-tabs"'
for t in overview output stages journal decisions; do
  mock_has run-detail-panel "AC3: the run detail panel has the '$t' tab" "data-tab=\"$t\""
done
for a in answer stop resume suspend; do
  mock_has run-detail-panel "AC3: the run detail panel offers '$a'" "data-action=\"$a\""
done
mock_has run-detail-panel "AC3: the run detail panel has a Close control" 'data-action="close"'
mock_has run-detail-panel "AC3: the run detail panel states the way back" 'data-back'
# real choices: at most two options per family, and the pick named in JOURNEY.md
for fam in run-detail run-ticket; do
  n=$(ls "$HERE" 2>/dev/null | grep -c "^$fam-.*\.html$")
  if [ "$n" -ge 1 ] && [ "$n" -le 2 ]; then
    ok "AC3: the $fam choice is mocked in $n option(s) (max 2)"
  else
    bad "AC3: the $fam choice is mocked in $n options (expected 1–2)"
  fi
  grep -Eq "^Pick: .*${fam}-[a-z]+\.html" "$JOURNEY" 2>/dev/null \
    && ok "AC3: JOURNEY.md names the pick for the $fam choice" \
    || bad "AC3: JOURNEY.md names no pick for the $fam choice"
done

# ------------------------------------------------- AC5 the in-place guarantee
journey_has "AC5: JOURNEY.md says the detail opens over the Runs page" '\*\*over the Runs page\*\*'
journey_says "AC5: Close, Esc, and Back all return to the same list, view mode, filter, and scroll" 'the same list, the same view mode, the same filter, and the same scroll position'
journey_has "AC5: the deep link opens the panel, not a second page" '^Deep links:'
mock_has run-detail-panel "AC5: the run detail mockup keeps the rail (it is not a page)" '<aside>'
mock_has run-detail-overlay "AC5: the overlay option also keeps the Runs list visible" 'data-region="runs-list"'
# the full-page shape chief-linear drew (breadcrumb into a detail page) must not
# reappear as a page: every run-detail mockup marks the list region.
for m in run-detail-panel run-detail-overlay; do
  if grep -q 'data-region="runs-list"' "$HERE/$m.html" 2>/dev/null; then
    ok "AC5: $m.html shows the list behind the detail"
  else
    bad "AC5: $m.html shows a detail with no list behind it (full-page detail)"
  fi
done

# -------------------------------------------------- AC6 one runs list, one home
found=$(grep -l 'data-region="runs-list"' "$HERE"/*.html 2>/dev/null | sed "s|$HERE/||;s|\.html$||" | tr '\n' ' ')
for m in $found; do
  case " $RUNS_MOCKUPS " in
    *" $m "*) : ;;
    *) bad "AC6: $m.html carries data-region=\"runs-list\" but is not a Runs state" ;;
  esac
done
[ -n "$found" ] && ok "AC6: the runs-list region appears only on Runs states ($found)"
for m in needs today chat phone-needs; do
  if grep -q 'data-region="runs-list"' "$HERE/$m.html" 2>/dev/null; then
    bad "AC6: $m.html repeats the runs list"
  else
    ok "AC6: $m.html carries no runs-list region"
  fi
done
grep -Eq '^Start page: \*\*Needs you\*\*' "$JOURNEY" 2>/dev/null \
  && ok "AC6: JOURNEY.md names Needs you as the home page of the journeys" \
  || bad "AC6: JOURNEY.md names no home page"

# ------------------------------------------------------------- AC7 page chrome
for m in $ALL; do
  f=$(html_of "$m")
  [ -f "$f" ] || { bad "AC7: $m.html is missing"; continue; }
  grep -q 'data-mockup=' "$f" && ok "AC7: $m carries data-mockup" || bad "AC7: $m has no data-mockup"
  grep -q 'aria-current="page"' "$f" && ok "AC7: $m marks the active rail item" || bad "AC7: $m has no active rail item"
  grep -qE '<h1|class="ph-h"' "$f" && ok "AC7: $m prints the page title" || bad "AC7: $m prints no title"
  grep -q 'data-actions' "$f" && ok "AC7: $m names its available actions" || bad "AC7: $m names no actions"
  case "$m" in
    needs|phone-needs) ok "AC7: $m is home — no back affordance required" ;;
    run-ticket-bar)
      grep -qE 'data-back|data-action="close"' "$f" \
        && ok "AC7: $m (a panel over home) offers Cancel/Esc as its way back" \
        || bad "AC7: $m has no way back" ;;
    *)
      grep -qE 'data-back|data-action="close"' "$f" \
        && ok "AC7: $m shows a way back" || bad "AC7: $m shows no way back" ;;
  esac
done

# ------------------------------------------------------------------ AC8 tokens
for m in $ALL; do
  f=$(html_of "$m")
  [ -f "$f" ] || continue
  grep -q 'href="../chief-linear/ui.css"' "$f" \
    && ok "AC8: $m links ../chief-linear/ui.css" || bad "AC8: $m does not link the design system"
done
if [ -f "$CSS" ]; then
  grep -oE '#[0-9a-fA-F]{3,8}|rgba\([^)]*\)' "$CSS" \
    | tr 'A-F' 'a-f' | tr -d ' ' | sed 's/^#//' | sort -u > "$WORK/tokens"
  newcolors=$(grep -ohE '#[0-9a-fA-F]{3,8}|rgba\([^)]*\)' "$HERE"/*.html \
    | tr 'A-F' 'a-f' | tr -d ' ' | sed 's/^#//' | sort -u)
  stray=""
  while IFS= read -r c; do
    [ -n "$c" ] || continue
    grep -Fxq -- "$c" "$WORK/tokens" || stray="$stray $c"
  done <<EOF
$newcolors
EOF
  if [ -z "$stray" ]; then
    ok "AC8: every colour literal in the new HTML is a chief-linear token value"
  else
    bad "AC8: colour literals outside the token set:$stray"
  fi
  # colour stays in the status icons: the new pages add no coloured rule,
  # background, or text declaration of their own.
  painted=""
  for m in $ALL; do
    hit=$(grep -ohE '(background|color|border-color|border-bottom-color)[[:space:]]*:[[:space:]]*#[0-9a-fA-F]{3,8}' "$HERE/$m.html" 2>/dev/null | sort -u)
    [ -n "$hit" ] && painted="$painted $m.html{$(printf '%s' "$hit" | tr '\n' ' ')}"
  done
  if [ -z "$painted" ]; then
    ok "AC8: no raw colour in a background, text, or border declaration (colour only in status icons)"
  else
    bad "AC8: raw colour in a paint declaration:$painted"
  fi
  if [ -n "$ROOT" ]; then
    if git -C "$ROOT" diff --quiet HEAD -- docs/mockups/chief-linear docs/mockups/chief-ui-canvas; then
      ok "AC8: chief-linear/ and chief-ui-canvas/ are unchanged"
    else
      bad "AC8: chief-linear/ or chief-ui-canvas/ is edited"
    fi
  else
    skip "AC8: chief-linear/ and chief-ui-canvas/ unchanged (not a git work tree)"
  fi
fi

# ------------------------------------------------------------------ AC9 index
INDEX="$HERE/index.html"
if [ -f "$INDEX" ]; then
  for m in $ALL; do
    grep -q "$m\.html" "$INDEX" && ok "AC9: index.html links $m.html" || bad "AC9: index.html does not link $m.html"
    for th in light dark; do
      grep -q "$m-$th\.png" "$INDEX" && ok "AC9: index.html links $m-$th.png" || bad "AC9: index.html does not link $m-$th.png"
    done
  done
  # every local href/src in index.html resolves
  broken=""
  while IFS= read -r l; do
    [ -n "$l" ] || continue
    [ -e "$HERE/$l" ] || broken="$broken $l"
  done <<EOF
$(grep -ohE '(href|src)="[^"#][^"]*"' "$INDEX" | sed -E 's/.*="([^"]*)"/\1/' | grep -v '^http' | sort -u)
EOF
  if [ -z "$broken" ]; then
    ok "AC9: every index.html link resolves to a present file"
  else
    if [ "$RENDERER" = absent ]; then
      skip "AC9: index.html links that resolve (missing:$broken)"
    else
      bad "AC9: index.html links to absent files:$broken"
    fi
  fi
else
  bad "AC9: no index.html"
fi

# ------------------------------------------------------------- AC10 render path
RENDER="$HERE/render.sh"
if [ -f "$RENDER" ]; then
  grep -q 'chief-conformance:cdt-714' "$RENDER" \
    && ok "AC10: render.sh names the sanctioned renderer (chief-conformance:cdt-714)" \
    || bad "AC10: render.sh does not name the sanctioned renderer"
  grep -qE 'docker run --rm --network=none' "$RENDER" \
    && grep -q '"\$IMAGE"' "$RENDER" \
    && ok "AC10: render.sh runs the pinned image as a container (docker run --rm --network=none \"\$IMAGE\")" \
    || bad "AC10: render.sh never runs the pinned image"
  grep -qE '^[[:space:]]+chromium --headless' "$RENDER" \
    && grep -qE '^[[:space:]]+--screenshot="/w/' "$RENDER" \
    && ok "AC10: render.sh runs chromium --headless ... --screenshot in the container" \
    || bad "AC10: render.sh has no chromium --headless --screenshot invocation"
  if grep -qiE 'wkhtmltoimage|playwright|puppeteer|cutycapt|phantomjs|firefox|screenshot[-_]cli|imagemagick|convert ' "$RENDER"; then
    bad "AC10: render.sh names an unsanctioned renderer"
  else
    ok "AC10: render.sh names no renderer besides the sanctioned one"
  fi
  grep -q 'TMPDIR' "$RENDER" \
    && ok "AC10: render.sh uses \"\${TMPDIR:-/tmp}\" for temp space" \
    || bad "AC10: render.sh has no TMPDIR-based temp space"
  grep -qE 'trap .*(rm -rf|cleanup)' "$RENDER" \
    && ok "AC10: render.sh cleans its temp space on exit" \
    || bad "AC10: render.sh leaves its temp space behind"
  grep -q 'crop-shot.sh' "$RENDER" \
    && ok "AC10: render.sh crops through the shipped netpbm pass" \
    || bad "AC10: render.sh does not use the shipped crop"
  grep -qE '1440,1043' "$RENDER" && grep -qE '500,990' "$RENDER" \
    && ok "AC10: render.sh sets the desktop and phone window sizes" \
    || bad "AC10: render.sh does not set both window sizes"
  outside=""
  grep -q 'cap="\$WORK/' "$RENDER" || outside="$outside capture-path-not-in-temp-dir"
  grep -qE -- '--screenshot="\$?\{?HERE' "$RENDER" && outside="$outside screenshot-into-mockup-dir"
  grep -qE -- '--screenshot=[^"]' "$RENDER" && outside="$outside unquoted-screenshot-path"
  if [ -z "$outside" ]; then
    ok "AC10: render.sh captures only into its temp dir, then places PNGs in this directory"
  else
    bad "AC10: render.sh captures outside the temp dir: $outside"
  fi
else
  bad "AC10: no render.sh"
fi

# ------------------------------------------------------------- AC11 real content
filler=$(grep -niE 'lorem|ipsum|placeholder text|TODO: fill|TBD|foo bar|example.com|your text|sample text' \
  "$HERE"/*.html "$HERE"/*.md "$HERE"/render.sh 2>/dev/null | head -5)
if [ -z "$filler" ]; then
  ok "AC11: no lorem ipsum or placeholder filler in the deliverables"
else
  bad "AC11: filler text found: $filler"
fi
for w in ticket state phase halt host model workflow stage journal; do
  if grep -qiE "(^|[^a-z])${w}s?([^a-z]|$)" "$JOURNEY" 2>/dev/null; then
    ok "AC11: JOURNEY.md uses the API's vocabulary ($w)"
  else
    bad "AC11: JOURNEY.md never names the API's '$w'"
  fi
done
# the mockups must speak the API's language, not generic dashboard words
mockwords=$(cat "$HERE"/needs.html "$HERE"/run-detail-panel.html 2>/dev/null)
for w in workflow_halt plan-approve tier-default orchestrate node-agent slot; do
  case "$mockwords" in
    *"$w"*) ok "AC11: the mockups carry the live field value '$w'" ;;
    *) bad "AC11: the mockups carry no '$w' — the data is not API-shaped" ;;
  esac
done
# invented ticket ids are the failure mode: every run id shown in a mockup must
# be one the provenance section records from the live GET reads (JOURNEY.md § 10),
# and the version tags must be a plausible patch line.
prov=$(awk '/^## 10\. Data provenance/,/^## 11\./' "$JOURNEY" 2>/dev/null)
if [ -n "$prov" ]; then
  ok "AC11: JOURNEY.md records the data provenance section"
  ids=$(grep -rhoE 'CDT-[0-9]+|devteam-setup-probe' "$HERE"/*.html | sort -u)
  spec=$(cat "$HERE/../../../specs/core/SPEC-056-chief-journey-design.md" 2>/dev/null || true)
  kids=$(awk '/^## 6\. The open CDT-787 children/,/^## 7\./' "$JOURNEY" 2>/dev/null)
  ALLOWED="$prov
$kids
$spec"
  unknown=""
  while IFS= read -r id; do
    [ -n "$id" ] || continue
    case "$id" in (devteam-setup-probe) continue ;; esac
    case "$ALLOWED" in *"$id"*) : ;; *) unknown="$unknown $id" ;; esac
  done <<EOF
$ids
EOF
  if [ -z "$unknown" ]; then
    ok "AC11: every run id in the mockups is recorded in the provenance read"
  else
    bad "AC11: run ids in the mockups with no provenance:$unknown"
  fi
  printf '%s' "$prov" | grep -q 'GET http://127.0.0.1:8090/v1/runs' \
    && ok "AC11: provenance names the GET /v1/runs read" || bad "AC11: provenance names no /v1/runs read"
  printf '%s' "$prov" | grep -q '/v1/halts' \
    && ok "AC11: provenance names the GET /v1/halts read" || bad "AC11: provenance names no /v1/halts read"
  printf '%s' "$prov" | grep -q '/events' \
    && ok "AC11: provenance names one run's /events read" || bad "AC11: provenance names no /events read"
else
  bad "AC11: JOURNEY.md records no data provenance"
fi

# one run, one row: the runs-list row count must equal the footer count it
# prints, and no run id may appear in two rows of the same view.
for v in runs-list runs-board; do
  ext=$( [ "$v" = runs-list ] && echo 'class="row' || echo 'class="card' )
  rows=$(grep -c "$ext" "$HERE/$v.html")
  foot=$(grep -oE '[0-9]+ runs' "$HERE/$v.html" | head -1 | awk '{print $1}')
  if [ -n "$foot" ] && [ "$rows" = "$foot" ]; then
    ok "AC11: $v.html renders $rows rows and prints '$foot runs'"
  else
    bad "AC11: $v.html renders $rows rows but prints '${foot:-no count} runs'"
  fi
  ids=$(grep -oE 'href="/runs/[^"/]+' "$HERE/$v.html" | sed 's|href="/runs/||' | sort)
  first=$(printf '%s\n' "$ids" | grep -v '/events$\|/output$' | sed 's|/.*||' | sort | uniq -d | tr '\n' ' ')
  if [ -z "$first" ]; then
    ok "AC11: $v.html shows each run once"
  else
    bad "AC11: $v.html repeats a run in the same view: $first"
  fi
done

# ------------------------------------------------------------------- report
printf '%s\n' "---"
printf '%s\n' "$PROG: $PASS passed, $FAILS failed, $SKIPS skipped (renderer: $RENDERER)"
if [ "$FAILS" -gt 0 ]; then
  printf '%s\n' "$PROG: FAIL"
  exit 1
fi
printf '%s\n' "$PROG: OK"
exit 0
