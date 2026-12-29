#!/usr/bin/env bash
# Shared helpers for the Chief UI's acceptance lanes (CDT-867, CDT-868, CDT-869,
# CDT-871). Sourced, never run. The caller owns its paths, its gates, and its
# rows; this file owns the readings the lanes would otherwise copy: the CSS
# declaration dump, the two byte-only PNG readings, the pinned capture run, and
# the row printer with the shell-proof shapes (has/hasnt/count_is/equals/
# section/body_of/in_body/out_of_body/go_body/in_go), the Esc arm the two
# overlay lanes pin (esc_close_arm), the DOM-dump reading-box extractor
# with its jq getter (pre_text/jq_r), and the served chiefd's lifecycle —
# one cleanup trap that kills the process group and keeps $WORK until the
# kill completes (chiefd_install_trap/chiefd_spawn_served/chiefd_stop,
# CDT-887 SPEC-061 AC1).
#
# The caller defines, before the first call:
#   IMAGE      the pinned conformance image (chief-conformance:cdt-714)
#   DOCKER_BIN the sanctioned docker client
#   ROOT       checkout used to resolve the baseline and its Git metadata
#   WEB        shipped web tree painted by the after-set
#   RENDER_DIR lane-owned render output directory
#   BEFORE     1 to render the baseline before-set
#   CROP       crop-shot.sh used by the pinned netpbm crop
#   IO         the lane's container-I/O folder (the capture logs land here)
#   ROWFMT     the row printf format (the lanes share one table shape)
#   PASS       the pass counter, started at 0
#   FAILS      the fail counter, started at 0
#   APP        the shipped page script, for the in_body/out_of_body readings
#
# render_set archives docs/internal/control-plane/lifecycle-graph.json with the
# baseline web tree and runs the baseline stager with GIT_DIR/GIT_WORK_TREE, so
# stage.sh resolves the extracted tree as its repo root. Its callers also own
# die for the existing exit-2 netpbm tool contract.
#
# The Go readings take their file as an argument, so the lane owns no more.

# row <ac> <check> <expected> <actual> <verdict> — one table row, and the lane's
# counters. A lane's own verdict word other than FAIL counts as a pass.
row() { # ac check expected actual verdict
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

# has <ac> <check> <file> <needle> — a fixed-string reading of one shipped file.
has() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the shipped text is present" "found" PASS
  else
    row "$1" "$2" "the shipped text is present" "absent: $4" FAIL
  fi
}

# hasnt <ac> <check> <file> <needle> — the reading's inverse.
hasnt() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the text stays out" "present: $4" FAIL
  else
    row "$1" "$2" "the text stays out" "absent" PASS
  fi
}

# count_is <ac> <check> <file> <needle> <n> — the needle lands exactly n times.
count_is() { # ac check file needle n
  local got
  got=$(grep -cF -- "$4" "$3")
  if [ "$got" = "$5" ]; then
    row "$1" "$2" "exactly $5" "$got" PASS
  else
    row "$1" "$2" "exactly $5" "$got" FAIL
  fi
}

# equals <ac> <check> <expected> <actual>
equals() { # ac check expected actual
  if [ "$3" = "$4" ]; then
    row "$1" "$2" "$3" "$4" PASS
  else
    row "$1" "$2" "$3" "$4" FAIL
  fi
}

# section <title> — the block's heading and its table header.
section() { printf '\n== %s\n' "$*"; printf "$ROWFMT" ac check expected actual result; }

# body_of <file> <func-name> — the shipped function, first line to its close.
body_of() {
  awk -v f="$2" '$0 ~ "^(async )?function "f"\\(" {g=1} g {print} g && /^\}/ {exit}' "$1"
}

# in_body <ac> <check> <func> <needle> — a pin on one shipped function of $APP,
# so a copy of the text elsewhere in the file cannot answer it.
in_body() { # ac check func needle
  if body_of "$APP" "$3" | grep -Fq -- "$4"; then
    row "$1" "$2" "in $3" "found" PASS
  else
    row "$1" "$2" "in $3" "absent: $4" FAIL
  fi
}

# out_of_body <ac> <check> <func> <needle> — the reading's inverse.
out_of_body() { # ac check func needle
  if body_of "$APP" "$3" | grep -Fq -- "$4"; then
    row "$1" "$2" "absent from $3" "present: $4" FAIL
  else
    row "$1" "$2" "absent from $3" "absent" PASS
  fi
}

# go_body <file> <func-name> — one Go func, first line to its closing brace.
go_body() {
  awk -v f="$2" '$0 ~ "^func .*"f"\\(" {g=1} g {print} g && /^}/ {exit}' "$1"
}

# esc_close_arm <file> — the shipped Esc arm that closes an open overlay in
# place: the arm's own body, from its guard line to its closing brace. The
# Needs-you lane and the Run-detail lane both read it (SPEC-056 ### CDT-871
# AC6), so the extraction ships here once and each lane keeps its own assertion.
esc_close_arm() {
  awk '/if \(isDetailOpen\(\) && !backThroughHistory\(\)\)/{f=1} f{print} f&&/^  \}/{exit}' "$1"
}

# pre_text <dump-file> <pre-id> — the hidden reading box's text out of a DOM
# dump: the staged driver's pinned <pre>, which the lane reads out of the dump,
# never off the screen. The Needs-you lane's driven block and answer-shot block
# share the extraction (SPEC-003 copy-extract).
pre_text() {
  sed -n "s/.*<pre id=\"$2\"[^>]*>\([^<]*\)<\/pre>.*/\1/p" "$1" | head -1
}

# jq_r <json> <program> — a `jq -r` reading of one JSON document that answers
# nothing on failure: an absent path prints empty and keeps the lane's row
# verdicts in play. The lane's getters bind their document and delegate here.
jq_r() { printf '%s' "$1" | command jq -r "$2" 2>/dev/null; }

# in_go <ac> <check> <file> <func> <needle> — a pin on one shipped Go func.
in_go() { # ac check file func needle
  if go_body "$3" "$4" | grep -Fq -- "$5"; then
    row "$1" "$2" "in $4" "found" PASS
  else
    row "$1" "$2" "in $4" "absent: $5" FAIL
  fi
}

# css_decls <sheet> — one "selector<TAB>declaration" line per declaration.
# The reading is the design-system lint's parser (web/css-lint.awk, dump mode):
# one CSS parser for the Chief lanes, so a one-line rule, a multi-line selector
# list, and a nested theme block all read the same way in every lane
# (Copy-extract, SPEC-003; CDT-890 rework 8). Comments are stripped, and a
# nested block reads as "parent child", so a media or theme rule is tellable
# from the plain one; @font-face descriptors and a media prelude carry no rule.
css_decls() {
  awk -v dump=1 -f "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/css-lint.awk" "$1" \
    | awk -F'\t' '$1 == "DECL" { print $2 "\t" $3 }'
}

# ---------------------------------------------------------------------------
# The chief-linear colour census (CDT-890 rework, Copy-extract under SPEC-003).
# Five UI lanes answer the same question about the surfaces they own: does every
# colour token a rule wears paint a colour the chief-linear sheet paints with, in
# light and in dark? The readings ship here once — the literal normalizer, the
# sheet's three sets, the theme blocks, the token reader with its var() chain,
# and the census walk — and each lane keeps only its own scope (the declarations
# it reads) and its own rows.
#
# The caller defines, before the first call:
#   UI_CSS   the checked-out chief-linear sheet (docs/mockups/chief-linear/ui.css)

# norm — the colour-literal normalizer: no space, lower-case hex.
norm() { tr -d ' \t' | tr 'A-F' 'a-f'; }

# sheet_sets <ui.css> — the sheet's token names, its declared values, and its
# colour literals, each normalized and sorted, into SHEET_TOKENS, SHEET_VALUES,
# and SHEET_LITS.
sheet_sets() {
  SHEET_TOKENS=$(tr '{};' '\n\n\n' < "$1" \
    | grep -oE '^[ \t]*--[a-z0-9-]+' | tr -d ' \t' | sort -u)
  SHEET_VALUES=$(tr '{};' '\n\n\n' < "$1" \
    | grep -oE -- '--[a-z0-9-]+:[ \t]*[^;}]+' \
    | sed -e 's/^--[^:]*:[ \t]*//' -e 's/[ \t]*$//' | tr 'A-F' 'a-f' | sort -u)
  SHEET_LITS=$(tr '{};' '\n\n\n' < "$1" \
    | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' | norm | sort -u)
}

# theme_decls <sheet.css> — the two theme blocks' declarations, into CENSUS_LIGHT
# and CENSUS_DARK (the css_decls parser's `:root` and `body.dark` rows).
theme_decls() {
  local tsv
  tsv=$(css_decls "$1")
  CENSUS_LIGHT=$(printf '%s\n' "$tsv" | awk -F'\t' '$1 == ":root"')
  CENSUS_DARK=$(printf '%s\n' "$tsv" | awk -F'\t' '$1 == "body.dark"')
}

# tok_value <theme decls> <token> — the value the theme declares, "" when absent.
tok_value() { # <theme decls> <token>
  printf '%s\n' "$1" | awk -F'\t' -v tk="$2" '
    index($2, tk ":") == 1 { v = $2; sub(/^[^:]*:[ \t]*/, "", v); sub(/[ \t;]+$/, "", v); print v; exit }'
}

# tok_final <theme decls> <token> — the value the token paints: var() chains are
# followed (bounded) to the painted value.
tok_final() { # <theme decls> <token>
  local tsv=$1 tk=$2 d=0 v
  while :; do
    v=$(tok_value "$tsv" "$tk")
    [ -n "$v" ] || { printf ''; return; }
    case "$v" in
      var\(--[a-z0-9-]*\))
        tk=$(printf '%s' "$v" | sed -e 's/^var(//' -e 's/)$//')
        d=$((d + 1)); [ "$d" -lt 6 ] && continue
        ;;
    esac
    printf '%s' "$v" | tr 'A-F' 'a-f'
    return
  done
}

# colour_census <tokens...> — walks each token in both themes and answers two
# lists: Foreign (a theme paints a colour the sheet paints with neither) and
# Both (a theme declares no value for the token). A name the sheet declares, or
# a value the sheet declares, passes. A composite value — a scrim, a shadow — is
# the sheet's own when every colour literal inside it (inner var() resolved
# against the theme block) is a literal the sheet paints with; an unresolved
# value stays a foreign colour. Reads SHEET_TOKENS, SHEET_VALUES, SHEET_LITS,
# CENSUS_LIGHT, and CENSUS_DARK (sheet_sets/theme_decls fill them).
colour_census() { # <tokens...>
  Foreign=""
  Both=""
  local TK THEME TSV VAL RVAL d2 inner iv CLITS STRAY L
  for TK in "$@"; do
    for THEME in light dark; do
      TSV="$CENSUS_LIGHT"
      [ "$THEME" = dark ] && TSV="$CENSUS_DARK"
      VAL=$(tok_final "$TSV" "$TK")
      if [ -z "$VAL" ]; then
        Both="$Both $THEME:$TK"
        continue
      fi
      printf '%s\n' "$SHEET_TOKENS" | grep -qx -- "$TK" && continue
      printf '%s\n' "$SHEET_VALUES" | grep -qxF -- "$VAL" && continue
      RVAL=$VAL
      d2=0
      while [ "$d2" -lt 6 ]; do
        inner=$(printf '%s' "$RVAL" | sed -n 's/.*var(--\([a-z0-9-]*\)).*/--\1/p')
        [ -n "$inner" ] || break
        iv=$(tok_value "$TSV" "$inner")
        [ -n "$iv" ] || break
        RVAL=${RVAL//var($inner)/$iv}
        d2=$((d2 + 1))
      done
      CLITS=$(printf '%s' "$RVAL" | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' \
        | tr -d ' \t' | tr 'A-F' 'a-f' | sort -u)
      if [ -z "$CLITS" ]; then
        Foreign="$Foreign $THEME:$TK($VAL)"
        continue
      fi
      STRAY=$(printf '%s\n' "$CLITS" | while IFS= read -r L; do
        printf '%s\n' "$SHEET_LITS" | grep -qxF -- "$L" || printf ' %s' "$L"
      done)
      [ -n "$STRAY" ] && Foreign="$Foreign $THEME:$TK($VAL)"
    done
  done
}

ihdr() { # ihdr <png> -> "WxH" from the IHDR chunk; bytes only, never pixels
  local f=$1
  [ -f "$f" ] || { printf 'missing\n'; return 0; }
  od -An -tu1 -N24 "$f" | tr -s ' \n' ' ' \
    | awk '{w=$17*16777216+$18*65536+$19*256+$20; h=$21*16777216+$22*65536+$23*256+$24; print w"x"h}'
}

md5() { md5sum "$1" | awk '{print $1}'; }

# run_shot <staging-dir> <screen> <theme> <open> <container-user>
#          [page] [window] [budget] — 0 when chromium left a capture. <open> is
# the page's own ?open= verb and may be empty for a screen the boot opens by
# itself. One attempt; the caller owns the single documented retry.
#
# The three optional tail arguments are the frame the shot rides and the time it
# gets: <page> is the staged page (index.html, frame-phone.html, a frame of the
# lane's own), <window> chromium's --window-size (default the 1440x900 frame:
# the pinned chromium carries 143 px of window chrome inside --window-size), and
# <budget> the --virtual-time-budget. The shell lane's render path paints both
# the desktop pages and the 390 px phone frames through here, so the container
# invocation ships once (Copy-extract, SPEC-003; CDT-890 rework 6).
run_shot() {
  local sd=$1 scr=$2 th=$3 op=$4 us=$5
  local pg=${6:-index.html} win=${7:-1440,1043} budget=${8:-3000}
  local url="file:///work/$pg?theme=$th"
  [ -n "$op" ] && url="$url&open=$op"
  "$DOCKER_BIN" run --rm --network=none --user "$us" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size="$win" --virtual-time-budget="$budget" \
    --screenshot="/work/$scr-$th-cap.png" \
    "$url" >"$IO/$scr-$th.log" 2>&1
  [ -s "$sd/$scr-$th-cap.png" ]
}

# renderer_missing prints the named missing renderer and returns 0; it returns
# 1 when the sanctioned client, daemon, and pinned image are all available.
renderer_missing() {
  if [ ! -x "$DOCKER_BIN" ]; then
    printf 'docker CLI absent: %s\n' "$DOCKER_BIN"
    return 0
  fi
  if ! "$DOCKER_BIN" info --format ok >/dev/null 2>&1; then
    printf 'docker daemon unreachable\n'
    return 0
  fi
  if ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
    printf 'pinned image absent: %s\n' "$IMAGE"
    return 0
  fi
  return 1
}

# painted_web_unchanged <root> <base> — true only when BEFORE=1 and the
# committed painted web tree at BASE is identical to HEAD. Test harness files
# and the lint parser do not paint and stay excluded.
painted_web_unchanged() {
  [ "$BEFORE" = "1" ] && git -C "$1" diff --quiet "$2" HEAD -- control-plane/cmd/chiefd/web \
    ':(exclude)control-plane/cmd/chiefd/web/test-*.sh' \
    ':(exclude)control-plane/cmd/chiefd/web/css-lint.awk'
}

# painted_web_diff <root> <base> — print the WEB_DIFF value without repeating
# the baseline guard in each lane.
painted_web_diff() {
  if painted_web_unchanged "$1" "$2"; then
    printf '0\n'
  else
    printf '1\n'
  fi
}

# AC8 — renders: the CDT-890 set, light and dark, bytes only
SHOT_SET="needs Needs page 1440x900
needs-1280 Needs page 1280x820
runs-list Runs page 1440x900
runs-list-1280 Runs page 1280x820
runs-board Kanban page 1440x900
runs-board-1280 Kanban page 1280x820
runs-timeline Timeline page 1440x900
runs-timeline-1280 Timeline page 1280x820
run-detail Detail page 1440x900 run-page&run=cdt-600-dogfood
run-detail-1280 Detail page 1280x820 run-page&run=cdt-600-dogfood
probe-detail Detail page 1440x900 run-page&run=devteam-setup-probe-r2
probe-detail-1280 Detail page 1280x820 run-page&run=devteam-setup-probe-r2
run-ticket RunTicket page 1440x900 run-ticket
run-ticket-1280 RunTicket page 1280x820 run-ticket
chat Chat page 1440x900
chat-1280 Chat page 1280x820
today Today page 1440x900
today-1280 Today page 1280x820
phone-needs PhoneNeeds phone 390x844
phone-runs Runs phone 390x844
phone-chat Chat phone 390x844
phone-today Phone phone 390x844
phone-detail PhoneDetail phone 390x844 sheet&run=cdt-600-dogfood
phone-probe-detail PhoneDetail phone 390x844 sheet&run=devteam-setup-probe-r2
phone-run-ticket RunTicket phone 390x844 run-ticket"

# CDT-920: the cdt-600 detail shots retain the stop-gate witness. CDT-956: the
# probe-r2 detail shots add a running attempt carrying superseded_by, so the
# live-row safety net moves these frames too. Frames outside this set need not move.
SHOT_DIFF_SET="run-detail run-detail-1280 phone-detail probe-detail probe-detail-1280 phone-probe-detail"

# A desktop capture rides a window whose viewport is the frame: the pinned
# chromium's window carries 143 px of chrome, so 1440x1043 gives 1440x900 and
# 1280x963 gives 1280x820 (the geometry lane's frames, same arithmetic).
shot_window() { case "$1" in 1440x900) printf '1440,1043' ;; 1280x820) printf '1280,963' ;; *) printf '500,990' ;; esac; }

# paint <tree-web> <staged-dir> <screen> <theme> <open> <frame> <window> <user>
# One sanctioned chromium run for one shot, through the shared capture helper
# (test-shots-lib.sh's run_shot): the page for a desktop shot, the lane's 390 px
# frame for a phone shot, each on its own window and 4 s budget.
paint() {
  local web=$1 sd=$2 scr=$3 th=$4 op=$5 fr=$6 win=$7 us=$8
  local target="index.html"
  [ "$fr" = phone ] && target="frame-phone.html"
  run_shot "$sd" "$scr" "$th" "$op" "$us" "$target" "$win" 4000
}

# render_one <tree-web> <dir> <out> <screen> <frame> <size> <open> — stage,
# capture (one permission retry, the rootless-daemon shape), crop, read bytes.
render_one() {
  local web=$1 dir=$2 out=$3 scr=$4 fr=$5 size=$6 op=$7
  local sd="$IO/${dir##*/}-$out" W H win US TH CAP PNG KIND SIZE DIM
  W=${size%x*}; H=${size#*x}
  win=$(shot_window "$size")
  US="${CHIEF_RENDER_USER:-$(id -u):$(id -g)}"
  if ! bash "$web/conformance/stage.sh" render "$scr" "$sd" >"$IO/stage.log" 2>&1; then
    sed -n '1,10p' "$IO/stage.log" >&2
    row "${SHOT_AC:-AC8}" "stage $out ($dir)" "the page stages" "stage.sh failed" FAIL
    return
  fi
  # A phone shot of a desktop screen rides the tree's own 390 px frame; stage.sh
  # ships it with the phone screens only.
  if [ "$fr" = phone ] && [ ! -f "$sd/frame-phone.html" ]; then
    cp "$web/conformance/frame-phone.html" "$sd/" || {
      row "${SHOT_AC:-AC8}" "stage $out ($dir)" "the 390 px frame" "frame-phone.html is unstaged" FAIL; return; }
  fi
  for TH in light dark; do
    CAP="$sd/$scr-$TH-cap.png"
    PNG="$dir/$out-$TH.png"
    if ! paint "$web" "$sd" "$scr" "$TH" "$op" "$fr" "$win" "$US" \
      && grep -q "Permission denied" "$IO/$scr-$TH.log" 2>/dev/null; then
      paint "$web" "$sd" "$scr" "$TH" "$op" "$fr" "$win" "0:0"
    fi
    if [ ! -s "$CAP" ]; then
      sed -n '1,8p' "$IO/$scr-$TH.log" >&2
      row "${SHOT_AC:-AC8}" "$out ($TH, $dir)" "chromium writes a capture" "chromium wrote none" FAIL
      continue
    fi
    if ! bash "$CROP" "$CAP" "$PNG" "$W" "$H" >"$IO/crop.log" 2>&1; then
      sed -n '1,6p' "$IO/crop.log" >&2
      row "${SHOT_AC:-AC8}" "$out ($TH, $dir)" "the crop to $size" "crop-shot.sh failed" FAIL
      continue
    fi
    KIND=$(file -b "$PNG"); SIZE=$(wc -c <"$PNG" | tr -d ' '); DIM=$(ihdr "$PNG")
    case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
    if [ "$DIM" = "${W}x${H}" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
      row "${SHOT_AC:-AC8}" "$out ($TH, $dir)" "PNG $size, bytes" "$DIM, $SIZE B" PASS
    else
      row "${SHOT_AC:-AC8}" "$out ($TH, $dir)" "PNG $size, bytes" "$KIND $DIM, $SIZE B" FAIL
    fi
  done
}

# baseline_frame_row <ac> <check> <after> <before> <web-diff> <base> — the
# shell lane's per-frame baseline assertion, including its named unchanged case.
baseline_frame_row() {
  local ac=$1 check=$2 after=$3 before=$4 web_diff=$5 base=$6
  if [ "$web_diff" = "0" ]; then
    row "$ac" "$check" "two distinct paints" "the web tree is unchanged at $base" PASS
  elif [ ! -f "$after" ] || [ ! -f "$before" ]; then
    row "$ac" "$check" "two distinct paints" "a PNG is missing" FAIL
  elif [ "$(md5 "$after")" = "$(md5 "$before")" ]; then
    row "$ac" "$check" "two distinct paints" "identical md5" FAIL
  else
    row "$ac" "$check" "two distinct paints" \
      "$(md5 "$after" | cut -c1-8)/$(md5 "$before" | cut -c1-8)" PASS
  fi
}

# baseline_summary_row <ac> <check> <nochange> <web-diff> <base> — the design
# lane's aggregate assertion with the same named unchanged case.
baseline_summary_row() {
  local ac=$1 check=$2 nochange=$3 web_diff=$4 base=$5
  if [ "$web_diff" = "0" ]; then
    row "$ac" "$check" "two distinct paints" "the web tree is unchanged at $base" PASS
  else
    equals "$ac" "$check" "0" "$nochange"
  fi
}

# render_set <ac> — resolve the baseline, stage both trees, and capture SHOT_SET.
# The caller owns ROOT, WEB, IO, RENDER_DIR, BEFORE, and the renderer checks.
render_set() {
  local ac=$1
  for T in pngtopnm pnmcut pnmtopng pnmfile; do
    command -v "$T" >/dev/null 2>&1 || die "$T is absent — the crop is a netpbm pass (the container ships none)"
  done
  SHOT_AC=$ac
  BASE=""
  if [ "$BEFORE" = "1" ]; then
    # The baseline is the merge base with the default branch; CHIEF_DS_BASELINE
    # names it explicitly. No baseline, no before-set: fail closed rather than
    # ship an after-set with no counterpart.
    BASE=${CHIEF_DS_BASELINE:-$(git -C "$ROOT" merge-base HEAD master 2>/dev/null)}
  fi
  if [ "$BEFORE" = "1" ] && [ -z "$BASE" ]; then
    row "$ac" "the before-set needs a baseline" "a merge base with master" "none (CHIEF_DS_BASELINE is unset and the merge base is empty)" FAIL
    BEFORE=0
  fi
  if ! mkdir -p "$IO"; then
    row "$ac" "the render lane stages" "$IO is writable" "cannot create $IO" FAIL
    return 1
  fi
  if ! mkdir -p "$RENDER_DIR/after" "$RENDER_DIR/before"; then
    row "$ac" "the render lane writes" "$RENDER_DIR is writable" "cannot create $RENDER_DIR" FAIL
    return 1
  fi
  if ! find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
    row "$ac" "the render lane clears its I/O folder" "$IO is emptied" "cannot clear $IO" FAIL
  fi
  BASE_WEB=""
  if [ "$BEFORE" = "1" ]; then
    # The baseline's own shipped files, unpacked outside the repo. Every PNG
    # stays under RENDER_DIR; the staged tree is harness state.
    BASE_TREE="$IO/baseline"
    BASE_GIT_DIR=$(git -C "$ROOT" rev-parse --absolute-git-dir 2>/dev/null) || BASE_GIT_DIR=""
    # stage.sh reads the lifecycle graph outside web and discovers its repo root
    # with git, so the extracted baseline needs both the graph and that metadata.
    if [ -z "$BASE_GIT_DIR" ] || ! mkdir -p "$BASE_TREE" \
      || ! git -C "$ROOT" archive "$BASE" control-plane/cmd/chiefd/web docs/internal/control-plane/lifecycle-graph.json \
           | tar -x -C "$BASE_TREE"; then
      row "$ac" "the baseline tree unpacks" "$BASE ships the web tree" "git archive failed" FAIL
      BEFORE=0
    else
      BASE_WEB="$BASE_TREE/control-plane/cmd/chiefd/web"
      row "$ac" "the before-set's baseline" "the tree at $BASE" "unpacked" PASS
    fi
  fi
  printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
  while IFS= read -r LINE || [ -n "$LINE" ]; do
    [ -n "$LINE" ] || continue
    set -- $LINE
    OUT=$1; SCR=$2; FR=$3; SIZE=$4; OP=${5:-}
    render_one "$WEB" "$RENDER_DIR/after" "$OUT" "$SCR" "$FR" "$SIZE" "$OP"
    if [ "$BEFORE" = "1" ]; then
      GIT_DIR="$BASE_GIT_DIR" GIT_WORK_TREE="$BASE_TREE" \
        render_one "$BASE_WEB" "$RENDER_DIR/before" "$OUT" "$SCR" "$FR" "$SIZE" "$OP"
    fi
  done <<SHOTS
$SHOT_SET
SHOTS
  return 0
}

# ---------------------------------------------------------------------------
# The served chiefd's lifecycle (CDT-887, SPEC-061 AC1). The lanes install ONE
# cleanup trap (EXIT, INT, TERM, HUP) the moment $WORK exists: it stops the
# lane's chiefd by its process group, waits for the exit, and only then removes
# $WORK — a die, a FAIL, or a signal between the spawn and the in-block stop
# leaves no chiefd and no directory torn out from under a live server.
# chiefd_spawn_served starts chiefd through setsid, so the pid is its own
# process-group leader: the group id is recorded as CHIEFD_PGID at spawn and
# the group kill reaches every process chiefd leaves behind — including after
# chiefd itself exits, the shape a kill-time `ps` lookup cannot see (CDT-887
# TL round 2).

# chiefd_kill_group <pgid> <sig> — signal a whole process group. The pgid is
# the one recorded at spawn (the spawned pid: setsid makes it the group
# leader), never re-derived at kill time — an exited leader answers no `ps`
# reading while its group members live, and those members are the leak.
# /bin/kill: the bash builtin resolves a pid that matches a job number as a
# job spec.
chiefd_kill_group() { /bin/kill "-$2" -- "-$1" 2>/dev/null; }

# chiefd_group_alive <pgid> — true while any member of the group lives. The
# `-pgid` probe answers both shapes at once: the leader alive, and the leader
# exited with members left (a process group outlives its leader).
chiefd_group_alive() { /bin/kill -0 -- "-$1" 2>/dev/null; }

# chiefd_target_kill <pid> <pgid> <sig> — signal the stop's target. With a
# recorded pgid (every chiefd_spawn_served spawn) the target is the group.
# With none, the caller tracked a bare pid that leads no group of its own — a
# spawn that skipped setsid — so the process is signalled alone: the `-pgid`
# form would answer ESRCH for a group that is not ours, and a kill that
# answers ESRCH leaves the child for chiefd_stop's `wait` to block on.
chiefd_target_kill() {
  if [ -n "$2" ]; then
    chiefd_kill_group "$2" "$3"
  else
    /bin/kill "-$3" "$1" 2>/dev/null
  fi
}

# chiefd_target_alive <pid> <pgid> — liveness of that same target: the group
# (any member, leader or not) when one is recorded, the process otherwise.
chiefd_target_alive() {
  if [ -n "$2" ]; then
    chiefd_group_alive "$2"
  else
    kill -0 "$1" 2>/dev/null
  fi
}

# chiefd_spawn_served <work> <port> <db> <log> [env assignments...] — start
# chiefd in its own process group, detached from the lane's, and record its pid
# in CHIEFD_PID and that group id in CHIEFD_PGID. setsid makes the spawned pid
# the group leader, so the pgid is the pid, and recording it at spawn is what
# lets the stop reach the group after chiefd exits. The remaining argv
# (DEVTEAM_MROOT=… form) lands as the command's own environment.
# CHIEFD_SPAWN_DIR, when set, is the working directory chiefd runs in (the
# record root the plugin seam resolves from).
chiefd_spawn_served() {
  local work=$1 port=$2 db=$3 log=$4
  shift 4
  # The pid must be the chiefd's: a `( cd … && setsid … ) &` subshell forks,
  # so $! is the subshell and the chiefd escapes the stop (CDT-887 P1 caught
  # exactly that leak). One backgrounded chain of execs keeps $! == chiefd.
  if [ -n "${CHIEFD_SPAWN_DIR:-}" ]; then
    setsid env "$@" sh -c 'cd "$1" && exec "$2/chiefd" -addr "127.0.0.1:$3" -db "$4"' \
      chiefd-spawn "$CHIEFD_SPAWN_DIR" "$work" "$port" "$db" >"$log" 2>&1 &
  else
    setsid env "$@" "$work/chiefd" -addr "127.0.0.1:$port" -db "$db" \
      >"$log" 2>&1 &
  fi
  CHIEFD_PID=$!
  CHIEFD_PGID=$CHIEFD_PID
}

# chiefd_free_port <lo> <hi> — a port the lane can own before it spawns. The
# served lanes pick a port at random; a port another chiefd still listens on —
# one an earlier lane run's stop leaked, hours ago — answers the readiness
# probe with its own journal, and the lane's served rows then read a
# stranger's serve while the lane's own journal gains nothing (the CDT-891 QA
# bounce-2 flake: the title row read `200 / 0` because the row was written
# into a deleted journal). The walk starts at a random port and answers the
# first whose TCP connect is refused — a live listener's connect succeeds —
# through bash's /dev/tcp, no tool beyond the shell the lanes run under.
chiefd_free_port() {
  local lo=$1 hi=$2 span p i=0
  # Two statements: the span's arithmetic must read lo and hi after the local
  # assignments land — one `local lo=… span=$((hi-lo+1))` line expands the
  # arithmetic before the assignments are made, and under the lanes' set -u
  # the function dies unbound.
  span=$((hi - lo + 1))
  p=$((lo + RANDOM % span))
  while [ "$i" -lt "$span" ]; do
    if ! (echo > "/dev/tcp/127.0.0.1/$p") 2>/dev/null; then
      printf '%s\n' "$p" || return 1
      return 0
    fi
    p=$((lo + (p - lo + 1) % span))
    i=$((i + 1))
  done
  return 1
}

# chiefd_wait_ready <port> — the served lanes' bounded start wait, with the
# one law that keeps the served rows the lane's own: a URL that answers while
# the spawned chiefd is already gone is a foreign server that holds the port,
# so READY stays 0 and the note names it instead of a serve the lane never
# made. The deadline is the lanes' own 20 s — no bound moves.
chiefd_wait_ready() {
  local port=$1 deadline
  deadline=$((SECONDS + 20))
  READY=0
  CHIEFD_READY_NOTE="chiefd never answered in 20 s"
  while [ "$SECONDS" -lt "$deadline" ]; do
    if curl -fsS -o /dev/null "http://127.0.0.1:$port/v1/runs" 2>/dev/null; then
      if chiefd_target_alive "$CHIEFD_PID" "$CHIEFD_PGID"; then
        READY=1
      else
        CHIEFD_READY_NOTE="a foreign chiefd holds port $port — the answers are not the lane's serve"
      fi
      return 0
    fi
    chiefd_target_alive "$CHIEFD_PID" "$CHIEFD_PGID" || return 0
    sleep 0.2
  done
}

# chiefd_stop — stop the lane's chiefd: SIGTERM to its recorded group, SIGKILL
# after a bounded wait, then reap the tracked pid. The group kill runs whether
# or not the tracked pid lives: the spawn leads its own group (setsid) and an
# exited chiefd can leave group members behind (CDT-887 TL). A caller that
# tracked a bare pid with no CHIEFD_PGID is stopped as a single process
# (chiefd_target_kill). Every wait carries its own deadline (SPEC-061).
chiefd_stop() {
  local pid=${CHIEFD_PID:-} pgid=${CHIEFD_PGID:-} deadline
  [ -n "$pid" ] || return 0
  chiefd_target_kill "$pid" "$pgid" TERM
  deadline=$((SECONDS + 10))
  while chiefd_target_alive "$pid" "$pgid" && [ "$SECONDS" -lt "$deadline" ]; do
    sleep 0.1
  done
  if chiefd_target_alive "$pid" "$pgid"; then
    chiefd_target_kill "$pid" "$pgid" KILL
    deadline=$((SECONDS + 5))
    while chiefd_target_alive "$pid" "$pgid" && [ "$SECONDS" -lt "$deadline" ]; do
      sleep 0.1
    done
  fi
  wait "$pid" 2>/dev/null
  CHIEFD_PID=""
  CHIEFD_PGID=""
  return 0
}

# chiefd_cleanup — the trap's body: stop the server, then remove $WORK.
chiefd_cleanup() {
  chiefd_stop
  [ -n "${WORK:-}" ] && rm -rf "$WORK"
  return 0
}

# chiefd_install_trap — the lane's one cleanup trap, installed the moment
# $WORK exists. A signal stops the server, removes $WORK, and ends the lane.
chiefd_install_trap() {
  trap 'chiefd_cleanup' EXIT
  trap 'chiefd_cleanup; trap - EXIT; exit 129' HUP
  trap 'chiefd_cleanup; trap - EXIT; exit 143' INT
  trap 'chiefd_cleanup; trap - EXIT; exit 143' TERM
}
