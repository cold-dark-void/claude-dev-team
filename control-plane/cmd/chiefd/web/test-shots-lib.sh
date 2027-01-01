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
#   IO         the lane's container-I/O folder (the capture logs land here)
#   ROWFMT     the row printf format (the lanes share one table shape)
#   PASS       the pass counter, started at 0
#   FAILS      the fail counter, started at 0
#   APP        the shipped page script, for the in_body/out_of_body readings
#
# The Go readings take their file as an argument, so the lane owns no more.

# row <ac> <check> <expected> <actual> <verdict> — one table row, and the lane's
# counters. A lane's own verdict word other than FAIL counts as a pass.
#
# The arity guard is shared on purpose: a sixth value lands in $6, so the verdict
# never prints and a FAIL tallies as a PASS (the CDT-904 TL round-3 blocker on
# the foot probe). A mis-arity call tallies as a FAIL and says so in the row, so
# every lane that sources this file proves its own table.
row() { # ac check expected actual verdict
  if [ "$#" -ne 5 ]; then
    printf "$ROWFMT" "${1:-?}" "${2:-?}" "five arguments" "$# arguments" FAIL
    FAILS=$((FAILS + 1))
    return
  fi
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
  local pg=${6:-index.html} win=${7:-1440,1043} budget=${8:-3000} q=${9:-}
  local url="file:///work/$pg?theme=$th" cap="$sd/$scr-$th-cap.png"
  [ -n "$op" ] && url="$url&open=$op"
  [ -n "$q" ] && url="$url&$q"
  # CDT-904 recovery r3 (D1): the capture is this run's own bytes. A tree that
  # outlives one frame (SHOT_CACHED) carries the previous width's capture at the
  # same path, and a container that cannot write it (the rootless-daemon shape)
  # would leave that stale frame standing. Delete first, so the reading below
  # answers "did THIS run paint?" and never "is a PNG here?".
  rm -f "$cap"
  "$DOCKER_BIN" run --rm --network=none --user "$us" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size="$win" --virtual-time-budget="$budget" \
    --screenshot="/work/$scr-$th-cap.png" \
    "$url" >"$IO/$scr-$th.log" 2>&1
  [ -s "$cap" ]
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

# painted_web_git_diff <root> [git-diff args] — the painted pathset shared by
# the baseline comparisons. Test harness files, the favicon, and the lint parser
# do not paint page captures.
painted_web_git_diff() {
  local root=$1
  shift
  git -C "$root" diff "$@" -- control-plane/cmd/chiefd/web \
    ':(exclude)control-plane/cmd/chiefd/web/test-*' \
    ':(exclude)control-plane/cmd/chiefd/web/conformance/live/live-check.js' \
    ':(exclude)control-plane/cmd/chiefd/web/favicon.ico' \
    ':(exclude)control-plane/cmd/chiefd/web/css-lint.awk'
}

# painted_web_delta <root> <base> [head] — capture both painted pathsets from
# one HEAD so committed and working-tree comparisons cannot name different trees.
painted_web_delta() {
  [ "${BEFORE:-0}" = "1" ] || return 1
  local root=$1 base=$2 head=${3:-}
  [ -n "$head" ] || head=$(git -C "$root" rev-parse HEAD) || return 1
  PAINTED_HEAD=$head
  PAINTED_COMMITTED=$(painted_web_git_diff "$root" --name-only "$base" "$head") || return 1
  PAINTED_CHANGED=$(painted_web_git_diff "$root" --name-only "$base") || return 1
  PAINTED_WORKING=$(painted_web_git_diff "$root" --name-only "$head") || return 1
  PAINTED_COMMITTED=$(sort <<<"$PAINTED_COMMITTED") || return 1
  PAINTED_CHANGED=$(sort <<<"$PAINTED_CHANGED") || return 1
  PAINTED_WORKING=$(sort <<<"$PAINTED_WORKING") || return 1
}

# painted_web_unchanged <root> <base> [head] — true only when BEFORE=1 and both
# painted pathsets are empty.
painted_web_unchanged() {
  local root=$1 base=$2 head=${3:-}
  painted_web_delta "$root" "$base" "$head" || return 1
  [ -z "$PAINTED_COMMITTED" ] && [ -z "$PAINTED_WORKING" ]
}

# CDT-959's named allowance is limited to its recorded painted baseline (or
# v2.10.68's identical painted baseline), CDT-959 commits, and three product
# files. Working edits stay within those files; unrelated diffs fail closed.
cdt959_nonvisual_web_diff() {
  local root=$1 base=$2 head=${3:-} base_commit subjects subject path
  local -a painted_files=(
    control-plane/cmd/chiefd/web/app.js
    control-plane/cmd/chiefd/web/index.html
    control-plane/cmd/chiefd/web/style.css
  )
  local painted_changed painted_base=0a612c64521566a57812fa285e9b1cbaff1ed26a
  local merged_base=3ed34e6dbcf0644d6f8b284cb94be6dac195d6b9
  painted_changed=$(printf '%s\n' "${painted_files[@]}")
  painted_web_delta "$root" "$base" "$head" || return 1
  [ "$PAINTED_CHANGED" = "$PAINTED_COMMITTED" ] || return 1
  if [ -n "$PAINTED_WORKING" ]; then
    while IFS= read -r path || [ -n "$path" ]; do
      case "$path" in
        "${painted_files[0]}"|"${painted_files[1]}"|"${painted_files[2]}") ;;
        *) return 1 ;;
      esac
    done <<< "$PAINTED_WORKING"
  fi
  [ -n "$PAINTED_CHANGED" ] || return 0
  [ "$PAINTED_CHANGED" = "$painted_changed" ] || return 1
  base_commit=$(git -C "$root" rev-parse "$base^{commit}") || return 1
  if [ "$base_commit" != "$painted_base" ]; then
    [ "$base_commit" = "$merged_base" ] || return 1
    git -C "$root" diff --quiet "$painted_base" "$base_commit" -- "${painted_files[@]}" || return 1
  fi
  git -C "$root" merge-base --is-ancestor "$base_commit" "$PAINTED_HEAD" || return 1
  subjects=$(git -C "$root" log --format=%s "$base_commit..$PAINTED_HEAD" -- "${painted_files[@]}") || return 1
  [ -n "$subjects" ] || return 1
  while IFS= read -r subject || [ -n "$subject" ]; do
    case "$subject" in
      *CDT-959*) ;;
      *) return 1 ;;
    esac
  done <<< "$subjects"
  return 0
}

# painted_web_diff <root> <base> — print 0 for an unchanged painted tree,
# nonvisual for CDT-959's named exception, or 1 for an ordinary painted diff.
# CHIEF_PAINTED_HEAD names the branch tip whose tree a release-state checkout
# stages; when set, it replaces HEAD for this comparison (invalid values fail closed).
painted_web_diff() {
  local head
  if [ -n "${CHIEF_PAINTED_HEAD:-}" ]; then
    head=$(git -C "$1" rev-parse --verify "${CHIEF_PAINTED_HEAD}^{commit}") || {
      printf '1\n' || return 1
      return 0
    }
  else
    head=$(git -C "$1" rev-parse HEAD) || head=HEAD
  fi
  if painted_web_unchanged "$1" "$2" "$head"; then
    printf '0\n' || return 1
  elif cdt959_nonvisual_web_diff "$1" "$2" "$head"; then
    printf 'nonvisual\n' || return 1
  else
    printf '1\n' || return 1
  fi
}

# shot_window <size> [viewport|legacy] — chromium's --window-size for a frame.
# The viewport form is CDT-904's screenshot path: the capture is the page's own
# rows. The legacy form retains CDT-890's 143 px window chrome for the before/
# after render set and its callers. Phone shots use 500,990 in both forms.
shot_window() { case "${2:-legacy}:$1" in
  viewport:1440x900) printf '1440,900' ;;
  viewport:1280x820) printf '1280,820' ;;
  legacy:1440x900) printf '1440,1043' ;;
  legacy:1280x820) printf '1280,963' ;;
  *) printf '500,990' ;; esac; }

# shot_source_dims <size> [viewport|legacy] — the IHDR a capture for this frame
# must carry before the crop. CDT-904's default is the viewport form; the
# legacy render set names its form explicitly.
shot_source_dims() {
  local w; w=$(shot_window "$1" "${2:-viewport}")
  printf '%sx%s' "${w%,*}" "${w#*,}"
}

# live_shot <staged-dir> <out> <theme> <size> <open> <run> [page] — sanctioned
# capture whose state rides the query (?theme, ?open, ?run), on the page the size
# needs: the page itself at the desktop frames, the 390 px phone frame at
# 390x844. One attempt; render_one owns the documented permission retry.
live_shot() {
  local sd=$1 out=$2 th=$3 size=$4 op=$5 run=$6
  local pg=${7:-} q=""
  [ -z "$pg" ] && { [ "$size" = "390x844" ] && pg=frame-phone.html || pg=index.html; }
  [ -n "$run" ] && q="run=$run"
  run_shot "$sd" "$out" "$th" "$op" "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
    "$pg" "$(shot_window "$size" viewport)" 4000 "$q"
}

# paint <tree-web> <staged-dir> <screen> <theme> <open> <frame> <window> <user>
# Legacy CDT-890 capture entry point. The window argument is explicit so the
# viewport and legacy shot_window forms remain compatible with both callers.
paint() {
  local web=$1 sd=$2 scr=$3 th=$4 op=$5 fr=$6 win=$7 us=$8
  local target="index.html"
  [ "$fr" = phone ] && target="frame-phone.html"
  run_shot "$sd" "$scr" "$th" "$op" "$us" "$target" "$win" 4000
}

# stage_fixture <tree-web> <screen> <scenario> <dest> — the default stager: the
# tree's own conformance/stage.sh fixture staging, plus the lane's 390 px frame
# for a screen stage.sh ships without one. <scenario> is the shared stager
# contract's slot and goes unused here.
stage_fixture() {
  local web=$1 scr=$2 dest=$4
  bash "$web/conformance/stage.sh" render "$scr" "$dest" >"$IO/stage.log" 2>&1 || return 1
  [ -f "$dest/frame-phone.html" ] \
    || cp "$web/conformance/frame-phone.html" "$dest/" 2>/dev/null || true
  return 0
}

# stage_live <tree-web> <screen> <scenario> <dest> [delay] — the live-snapshot
# stager: the served page wired to the recorded fixture, with every fetch
# intercepted by conformance/live/live-view.js. Needs the lane's live inputs set:
# $STUB (the stream stub), $READER (live-view.js), $BOOTJS (live-boot.js),
# $DRIVER (live-check.js), $FPHONE (the 390 px frame), $SNAP (snapshot.json).
# <delay> holds every intercept that long, for the in-flight DOM probe.
stage_live() {
  local web=$1 scr=$2 scn=$3 dest=$4 delay=${5:-0}
  rm -rf "$dest"; mkdir -p "$dest/fonts" || return 1
  cp "$web/app.js" "$web/style.css" "$web/halt-question.js" "$dest/" || return 1
  cp "$STUB" "$dest/stub.js" || return 1
  cp "$READER" "$BOOTJS" "$DRIVER" "$FPHONE" "$dest/" || return 1
  cp "$HERE/conformance/cdt904-dom.js" "$dest/" || return 1
  cp "$web"/fonts/*.woff2 "$dest/fonts/" || return 1
  sed -e 's#src="/static/halt-question.js"#src="halt-question.js"#' \
      -e 's#href="/static/style.css"#href="style.css"#' \
      -e "s#<script src=\"/static/app.js\"></script>#<script src=\"conf-boot.js\"></script><script src=\"stub.js\"></script><script src=\"live-view.js\"></script><script src=\"live-boot.js\"></script><script src=\"app.js\"></script><script src=\"cdt904-dom.js\"></script>#" \
      "$web/index.html" > "$dest/index.html" || return 1
  sed 's#url("/static/fonts/#url("fonts/#g' "$web/style.css" > "$dest/style.css" || return 1
  { printf 'window.__liveNative={setTimeout:window.setTimeout.bind(window),clearTimeout:window.clearTimeout.bind(window)};\n'
    printf 'window.__conf='
    jq -nc --arg screen "$scr" --arg scenario "$scn" --argjson delay "$delay" --slurpfile snap "$SNAP" \
      '{side:"render",screen:$screen,pick:"CDT-867",scenario:$scenario,delay:$delay,theme:"",ds:false,audit:false,
        fixture:{provenance:{clock:$snap[0].provenance.clock}},
        live:{provenance:$snap[0].provenance,docs:$snap[0].docs}}'
    printf ';\n'; } > "$dest/conf-boot.js" || return 1
  return 0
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

# render_one <tree-web> <dir> <out> <screen> <frame> <size> <open> <run>
#            [scenario] — one shot through the shared shapes: stage (once per
# screen when SHOT_CACHED=1), capture both themes with the one documented
# permission retry (the rootless-daemon shape), crop, and read the bytes.
#
# The lane's hooks, set before the first call:
#   SHOT_AC        the row's acceptance-criterion label (default AC8)
#   SHOT_STAGER    the staging function (default stage_fixture; a live-snapshot
#                  lane names its own, called as <web> <screen> <scenario> <dest>)
#   SHOT_CACHED    1 keeps a staged tree across the theme and width loop
#   SHOT_MIN_BYTES the byte floor; "scaled" pays the frame's own pixel budget
#                  (20 000 B per 1 296 000 px, the 1440x900 pair's pinned floor)
#   SHOT_PNG_SUFFIX  the PNG name's tail: "-$size" (default) for a lane that
#                  shoots one screen at several widths, "" for a set that names
#                  the frame in the shot name itself
render_one() {
  # <run> is optional: a fixture screen opens by its own action alone and needs
  # no run id, so a caller may pass seven args under set -u.
  local web=$1 dir=$2 out=$3 scr=$4 fr=$5 size=$6 op=$7 run=${8:-} scn=${9:-}
  local sd="$IO/render-$dir-$out" W H CAP PNG KIND SIZE DIM TH US MIN SUF PAGE SRC CDIM LEGACY win
  local AC=${SHOT_AC:-AC8} STAGER=${SHOT_STAGER:-stage_fixture}
  LEGACY=${SHOT_LEGACY:-0}
  W=${size%x*}; H=${size#*x}
  US="${CHIEF_RENDER_USER:-$(id -u):$(id -g)}"
  SUF=${SHOT_PNG_SUFFIX--$size}
  [ "$LEGACY" = "1" ] && SUF=""
  if [ "${SHOT_MIN_BYTES:-}" = "scaled" ]; then
    MIN=$(( W * H * 20000 / 1296000 ))
  else
    MIN=${SHOT_MIN_BYTES:-20000}
  fi
  if [ "$LEGACY" = "1" ]; then
    if ! bash "$web/conformance/stage.sh" render "$scr" "$sd" >"$IO/stage.log" 2>&1; then
      sed -n '1,10p' "$IO/stage.log" >&2
      row "$AC" "stage $out ($dir)" "the page stages" "stage.sh failed" FAIL
      return
    fi
    if [ "$fr" = phone ] && [ ! -f "$sd/frame-phone.html" ]; then
      cp "$web/conformance/frame-phone.html" "$sd/" || {
        row "$AC" "stage $out ($dir)" "the 390 px frame" "frame-phone.html is unstaged" FAIL
        return
      }
    fi
  elif [ "${SHOT_CACHED:-0}" = "1" ] && [ -f "$sd/index.html" ]; then
    :
  elif ! "$STAGER" "$web" "$scr" "$scn" "$sd"; then
    sed -n '1,10p' "$IO/stage.log" >&2 2>/dev/null
    row "$AC" "stage $out ($dir)" "the page stages" "the stager failed" FAIL
    return
  fi
  # AC8 supersedes the old mockup sheet; restore that sheet only in the
  # pixel-gate fixture, not in the served page or the run-detail geometry lane.
  if [ "$STAGER" = "mockup_stage" ] && [ "$scr" = "run-detail-overlay" ] \
    && grep -qF 'left:224px;top:0;right:0;bottom:0' "$web/style.css"; then
    cat >> "$sd/style.css" <<'EOF' || return 1
body[data-view="runs"][data-screen="desktop"][data-run-detail="open"] .card2{position:fixed;left:50%;top:72px;right:auto;bottom:auto;width:900px;transform:translateX(-50%);max-height:760px;display:block}
body[data-view="runs"][data-screen="desktop"][data-run-detail="open"] .cols{flex:initial;min-height:initial}
body[data-view="runs"][data-screen="desktop"][data-run-detail="open"] .card2 .log{min-height:initial;overflow:visible;overflow-y:visible}
EOF
  fi
  for TH in light dark; do
    PAGE=index.html
    [ "$fr" = phone ] && PAGE=frame-phone.html
    if [ "$LEGACY" = "1" ]; then
      CAP="$sd/$scr-$TH-cap.png"
      PNG="$dir/$out-$TH.png"
      SRC=$(shot_source_dims "$size" legacy)
      win=$(shot_window "$size" legacy)
    else
      CAP="$sd/$out-$TH-cap.png"
      PNG="$dir/$out-$TH$SUF.png"
      SRC=$(shot_source_dims "$size" viewport)
    fi
    # CDT-904 recovery r3 (D1): one frame, one capture. Delete the path the
    # container writes (run_shot does the same at its own end), take the shot,
    # and refuse the crop unless THIS frame's capture is on disk at the frame's
    # own size — the rootless-daemon shape refuses the unprivileged write, and a
    # capture the previous width left behind is not a fresh paint.
    rm -f "$CAP"
    if [ "$LEGACY" = "1" ]; then
      if ! paint "$web" "$sd" "$scr" "$TH" "$op" "$fr" "$win" "$US" \
        && grep -q "Permission denied" "$IO/$scr-$TH.log" 2>/dev/null; then
        paint "$web" "$sd" "$scr" "$TH" "$op" "$fr" "$win" "0:0"
      fi
    else
      live_shot "$sd" "$out" "$TH" "$size" "$op" "$run" "$PAGE"
      if [ ! -s "$CAP" ] \
        || grep -q "Permission denied" "$IO/$out-$TH.log" 2>/dev/null; then
        CHIEF_RENDER_USER=0:0 live_shot "$sd" "$out" "$TH" "$size" "$op" "$run" "$PAGE"
        CHIEF_RENDER_USER=$US
      fi
    fi
    if [ ! -s "$CAP" ]; then
      sed -n '1,8p' "$IO/$out-$TH.log" >&2
      row "$AC" "$out ($TH, $size, $dir)" "chromium writes a capture" \
        "chromium wrote none" FAIL
      continue
    fi
    CDIM=$(ihdr "$CAP")
    if [ "$CDIM" != "$SRC" ]; then
      row "$AC" "$out ($TH, $size, $dir)" "a fresh $SRC capture" \
        "the capture reads $CDIM — a frame this shot never painted" FAIL
      continue
    fi
    if ! bash "$CROP" "$CAP" "$PNG" "$W" "$H" >"$IO/crop.log" 2>&1; then
      sed -n '1,6p' "$IO/crop.log" >&2
      row "$AC" "$out ($TH, $size, $dir)" "the crop to $size" \
        "crop-shot.sh failed" FAIL
      continue
    fi
    KIND=$(file -b "$PNG"); SIZE=$(wc -c <"$PNG" | tr -d ' '); DIM=$(ihdr "$PNG")
    case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
    if [ "$DIM" = "${W}x${H}" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt "$MIN" ]; then
      row "$AC" "$out ($TH, $size, $dir)" "PNG $size, over $MIN B" \
        "$DIM, $SIZE B" PASS
    else
      row "$AC" "$out ($TH, $size, $dir)" "PNG $size, over $MIN B" \
        "$KIND $DIM, $SIZE B" FAIL
    fi
  done
}

# selftest_shots — the shared render path's own proof (CDT-904 recovery r3, D1):
# a capture the previous frame left behind is never cropped into a PNG. Three
# synthetic shots of one staged tree, through a stubbed capture and the crop the
# lane really runs:
#   1. the container writes nothing (the rootless daemon's "Permission denied"
#      shape) while the tree carries the desktop's 1440x900 capture — the render
#      must pay FAIL rows and paint no PNG, and the stale frame must be gone;
#   2. the container answers with the desktop's frame under a phone shot — the
#      IHDR guard refuses it: FAIL rows, no PNG;
#   3. the container answers with the phone frame's own 500x990 capture — the
#      crop runs: PASS rows and the 390x844 PNG on disk.
# Each case runs in a subshell with its own counters, so a stubbed capture never
# reaches the lane's real shots and the synthetic rows never tally in them. The
# readings ride the caller's row(), so a render path that quietly accepted the
# stale frame is a lane FAIL, not a quiet pass.
selftest_shots() { # <ac label>
  local AC=${1:-AC15} ROOT KEEP_IO KEEP_AC KEEP_MIN KEEP_CACHED R DIM
  [ -n "${CROP:-}" ] && [ -f "${CROP:-}" ] \
    || { row "$AC" "the shot self-test" "the lane names its crop (CROP)" \
      "no crop-shot.sh to run" FAIL; return 1; }
  ROOT=$(mktemp -d "${TMPDIR:-/tmp}/chief-shots-selftest.XXXXXX") \
    || { row "$AC" "the shot self-test" "a writable temp root" "mktemp failed" FAIL
         return 1; }
  pgmramp -lr 1440 900 | pnmtopng > "$ROOT/desktop.png" 2>/dev/null
  pgmramp -lr 500 990 | pnmtopng > "$ROOT/phone.png" 2>/dev/null
  if [ ! -s "$ROOT/desktop.png" ] || [ ! -s "$ROOT/phone.png" ]; then
    row "$AC" "the shot self-test" "netpbm paints the two synthetic frames" \
      "pgmramp/pnmtopng wrote none" FAIL
    rm -rf "$ROOT"; return 1
  fi
  KEEP_IO=$IO KEEP_AC=${SHOT_AC:-} KEEP_MIN=${SHOT_MIN_BYTES:-}
  KEEP_CACHED=${SHOT_CACHED:-}
  IO="$ROOT/io"; mkdir -p "$IO" "$ROOT/after"
  SHOT_AC=$AC SHOT_MIN_BYTES=1 SHOT_CACHED=1
  # One staged tree per case: SHOT_CACHED's own branch (index.html on disk), so
  # the stager is not in the reading. The capture stub is the whole fake render.
  # $1 staged dir, $2 out, $3 theme — the live_shot contract.
  # shellcheck disable=SC2329  # the subshells below call these by name
  selftest_seed() { rm -rf "$1"; mkdir -p "$1"; : > "$1/index.html"; }
  # Case 1 — the write is refused and the desktop's capture stands in the tree.
  R=$( { FAILS=0; PASS=0
         selftest_seed "$IO/render-$ROOT/after-stale"
         cp "$ROOT/desktop.png" "$IO/render-$ROOT/after-stale/stale-light-cap.png"
         cp "$ROOT/desktop.png" "$IO/render-$ROOT/after-stale/stale-dark-cap.png"
         live_shot() { printf 'png: Permission denied\n' > "$IO/$2-$3.log"; return 1; }
         render_one "$ROOT" "$ROOT/after" stale phone phone 390x844 "" "" ""
         printf 'COUNTS %s %s %s\n' "$FAILS" "$PASS" \
           "$([ -e "$IO/render-$ROOT/after-stale/stale-light-cap.png" ] && echo kept || echo gone)"
       } | tail -1 )
  if [ "$R" = "COUNTS 2 0 gone" ] \
    && [ ! -e "$ROOT/after/stale-light-390x844.png" ] \
    && [ ! -e "$ROOT/after/stale-dark-390x844.png" ]; then
    row "$AC" "selftest: a stale capture is never cropped" \
      "2 FAIL rows, the stale frame deleted, no PNG" "$R, no PNG" PASS
  else
    row "$AC" "selftest: a stale capture is never cropped" \
      "2 FAIL rows, the stale frame deleted, no PNG" "$R" FAIL
  fi
  # Case 2 — the container answers, with the desktop's frame under a phone shot.
  R=$( { FAILS=0; PASS=0
         selftest_seed "$IO/render-$ROOT/after-wrong"
         live_shot() { cp "$ROOT/desktop.png" "$1/$2-$3-cap.png"; return 0; }
         render_one "$ROOT" "$ROOT/after" wrong phone phone 390x844 "" "" ""
         printf 'COUNTS %s %s\n' "$FAILS" "$PASS"
       } | tail -1 )
  if [ "$R" = "COUNTS 2 0" ] \
    && [ ! -e "$ROOT/after/wrong-light-390x844.png" ]; then
    row "$AC" "selftest: a capture of the wrong frame is refused" \
      "2 FAIL rows, no PNG" "$R, no PNG" PASS
  else
    row "$AC" "selftest: a capture of the wrong frame is refused" \
      "2 FAIL rows, no PNG" "$R" FAIL
  fi
  # Case 3 — the frame's own capture: the crop runs and the PNG lands.
  R=$( { FAILS=0; PASS=0
         selftest_seed "$IO/render-$ROOT/after-fresh"
         live_shot() { cp "$ROOT/phone.png" "$1/$2-$3-cap.png"; return 0; }
         render_one "$ROOT" "$ROOT/after" fresh phone phone 390x844 "" "" ""
         printf 'COUNTS %s %s\n' "$FAILS" "$PASS"
       } | tail -1 )
  DIM=$(ihdr "$ROOT/after/fresh-light-390x844.png")
  if [ "$R" = "COUNTS 0 2" ] && [ "$DIM" = "390x844" ]; then
    row "$AC" "selftest: the frame's own capture crops" \
      "2 PASS rows, a 390x844 PNG" "$R, $DIM" PASS
  else
    row "$AC" "selftest: the frame's own capture crops" \
      "2 PASS rows, a 390x844 PNG" "$R, $DIM" FAIL
  fi
  unset -f selftest_seed 2>/dev/null
  IO=$KEEP_IO SHOT_AC=$KEEP_AC SHOT_MIN_BYTES=$KEEP_MIN SHOT_CACHED=$KEEP_CACHED
  rm -rf "$ROOT"
}

# CDT-959's recorded identical-frame allowance. Every other frame keeps the
# ordinary distinct-paint assertion, including when the painted diff is named.
CDT959_NONVISUAL_FRAMES="runs-timeline runs-timeline-1280 chat chat-1280 phone-chat phone-detail needs-empty needs-halt runs-list runs-board run-overlay today phone"
cdt959_nonvisual_frame() {
  [ -n "${1:-}" ] || return 1
  case " $CDT959_NONVISUAL_FRAMES " in
    *" $1 "*) return 0 ;;
    *) return 1 ;;
  esac
}

# baseline_nonvisual_row <ac> <check> <after> <before> <base> <frame> —
# different bytes pass ordinarily; identical bytes need the named frame.
baseline_nonvisual_row() {
  local ac=$1 check=$2 after=$3 before=$4 base=$5 frame=${6:-} verdict actual
  if [ "$(md5 "$after")" != "$(md5 "$before")" ]; then
    verdict=PASS
    actual="distinct paints; CDT-959 scoped diff at $base"
  elif cdt959_nonvisual_frame "$frame"; then
    verdict=PASS
    actual="identical md5; named CDT-959 non-visual frame $frame"
  else
    verdict=FAIL
    actual="identical md5; no named CDT-959 allowance for ${frame:-unknown frame}"
  fi
  row "$ac" "$check" "two distinct paints" "$actual" "$verdict"
}

# baseline_frame_row <ac> <check> <after> <before> <web-diff> <base> <frame> —
# the shell lane's per-frame baseline assertion, including named unchanged and
# CDT-959 non-visual cases.
baseline_frame_row() {
  local ac=$1 check=$2 after=$3 before=$4 web_diff=$5 base=$6 frame=${7:-}
  if [ "$web_diff" = "0" ]; then
    row "$ac" "$check" "two distinct paints" "the web tree is unchanged at $base" PASS
  elif [ ! -f "$after" ] || [ ! -f "$before" ]; then
    row "$ac" "$check" "two distinct paints" "a PNG is missing" FAIL
  elif [ "$web_diff" = "nonvisual" ]; then
    baseline_nonvisual_row "$ac" "$check" "$after" "$before" "$base" "$frame"
  elif [ "$(md5 "$after")" = "$(md5 "$before")" ]; then
    row "$ac" "$check" "two distinct paints" "identical md5" FAIL
  else
    row "$ac" "$check" "two distinct paints" \
      "$(md5 "$after" | cut -c1-8)/$(md5 "$before" | cut -c1-8)" PASS
  fi
}

# baseline_summary_row <ac> <check> <nochange> <web-diff> <base> — the design
# lane's aggregate assertion with the named unchanged case.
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
  # The upstream render set uses the legacy window, capture-name, and output
  # contract; render_one's default remains CDT-904's live-snapshot contract.
  local SHOT_LEGACY=1 SHOT_STAGER=stage_fixture SHOT_CACHED=0 SHOT_MIN_BYTES=20000 SHOT_PNG_SUFFIX=""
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

# chiefd_wait_ready <port> [path] [seconds] — the served lanes' bounded start
# wait. The default remains /v1/runs and 20 s; browser lanes can wait on
# /v1/version with their existing deadline. A URL that answers while the
# spawned chiefd is already gone is a foreign server, so READY stays 0.
chiefd_wait_ready() {
  local port=$1 path=${2:-/v1/runs} timeout=${3:-20} deadline
  case $timeout in
    ''|*[!0-9]*) return 1 ;;
  esac
  deadline=$((SECONDS + timeout))
  READY=0
  CHIEFD_READY_NOTE="chiefd never answered in $timeout s"
  while [ "$SECONDS" -lt "$deadline" ]; do
    if curl -fsS -m 1 -o /dev/null "http://127.0.0.1:$port$path" 2>/dev/null; then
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

# browser_cleanup — stop the lane's Chromium container and process group.
browser_cleanup() {
  if [ -n "${BROWSER_NAME:-}" ]; then
    timeout 5 "$DOCKER_BIN" rm -f "$BROWSER_NAME" >/dev/null 2>&1 || true
  fi
  if [ -n "${BROWSER_PID:-}" ]; then
    /bin/kill -TERM -- "-$BROWSER_PID" 2>/dev/null || true
  fi
  return 0
}

# browser_spawn <name> <port> <profile> <log> — launch the pinned Chromium
# with a recorded process-group pid for browser_cleanup.
browser_spawn() {
  local name=$1 port=$2 profile=$3 log=$4
  setsid "$DOCKER_BIN" run --rm --name "$name" --network=host \
    --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp -e HOME=/tmp "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --disable-background-networking --disable-component-update --no-first-run \
    --remote-debugging-port="$port" --remote-debugging-address=127.0.0.1 \
    --remote-allow-origins='*' --user-data-dir="$profile" \
    --window-size=1440,900 about:blank >"$log" 2>&1 &
  BROWSER_PID=$!
}

# browser_wait_ready <port> — bounded DevTools readiness wait; READY is 1 only
# when this lane's Chromium answers /json/version.
browser_wait_ready() {
  local port=$1 deadline
  deadline=$((SECONDS + 20))
  READY=0
  while [ "$SECONDS" -lt "$deadline" ]; do
    if curl -fsS -m 1 -o /dev/null "http://127.0.0.1:$port/json/version" 2>/dev/null; then
      READY=1
      return 0
    fi
    sleep 0.2
  done
  return 0
}

# chiefd_cleanup — the shared trap body: stop browser and server, run the
# lane's optional hook, then remove $WORK.
chiefd_cleanup() {
  browser_cleanup
  chiefd_stop
  if [ -n "${LANE_CLEANUP_HOOK:-}" ]; then
    "$LANE_CLEANUP_HOOK" || return 1
  fi
  if [ -n "${WORK:-}" ]; then
    rm -rf "$WORK" || return 1
  fi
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
