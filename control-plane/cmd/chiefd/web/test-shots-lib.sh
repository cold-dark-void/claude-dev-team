#!/usr/bin/env bash
# Shared helpers for the Chief UI's acceptance lanes (CDT-867, CDT-868, CDT-869,
# CDT-871). Sourced, never run. The caller owns its paths, its gates, and its
# rows; this file owns the readings the lanes would otherwise copy: the CSS
# declaration dump, the two byte-only PNG readings, the pinned capture run, and
# the row printer with the shell-proof shapes (has/hasnt/count_is/equals/
# section/body_of/in_body/out_of_body/go_body/in_go), the Esc arm the two
# overlay lanes pin (esc_close_arm), and the DOM-dump reading-box extractor
# with its jq getter (pre_text/jq_r).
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
# Comments are stripped, and a nested block reads as "parent child" so a media
# or theme rule is tellable from the plain one.
css_decls() {
  awk '
    BEGIN { inc = 0; sel = ""; at = "" }
    {
      line = $0
      while (1) {
        if (inc) {
          e = index(line, "*/")
          if (e == 0) { line = ""; break }
          line = substr(line, e + 2); inc = 0
        }
        c = index(line, "/*")
        if (c == 0) break
        line = substr(line, 1, c - 1); inc = 1
      }
      gsub(/^[ \t]+|[ \t]+$/, "", line)
      if (line == "") next
      if (substr(line, length(line), 1) == "{") {
        head = substr(line, 1, length(line) - 1)
        gsub(/^[ \t]+|[ \t]+$/, "", head)
        if (substr(head, 1, 1) == "@") { at = head; next }
        sel = (sel == "" ? head : sel " " head); next
      }
      if (substr(line, length(line), 1) == "}") {
        if (sel != "") { sel = ""; next }
        at = ""; next
      }
      n = split(line, parts, ";")
      for (i = 1; i <= n; i++) {
        d = parts[i]
        gsub(/^[ \t]+|[ \t]+$/, "", d)
        if (d == "") continue
        print sel "\t" d
      }
    }' "$1"
}

ihdr() { # ihdr <png> -> "WxH" from the IHDR chunk; bytes only, never pixels
  local f=$1
  [ -f "$f" ] || { printf 'missing\n'; return 0; }
  od -An -tu1 -N24 "$f" | tr -s ' \n' ' ' \
    | awk '{w=$17*16777216+$18*65536+$19*256+$20; h=$21*16777216+$22*65536+$23*256+$24; print w"x"h}'
}

md5() { md5sum "$1" | awk '{print $1}'; }

# run_shot <staging-dir> <screen> <theme> <open> <container-user> — 0 when
# chromium left a capture. <open> is the page's own ?open= verb and may be empty
# for a screen the boot opens by itself. One attempt; the caller owns the single
# documented retry.
run_shot() {
  local sd=$1 scr=$2 th=$3 op=$4 us=$5
  local url="file:///work/index.html?theme=$th"
  [ -n "$op" ] && url="$url&open=$op"
  "$DOCKER_BIN" run --rm --network=none --user "$us" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size=1440,1043 --virtual-time-budget=3000 \
    --screenshot="/work/$scr-$th-cap.png" \
    "$url" >"$IO/$scr-$th.log" 2>&1
  [ -s "$sd/$scr-$th-cap.png" ]
}
