#!/usr/bin/env bash
# Shared helpers for the Chief UI's acceptance lanes (CDT-867, CDT-868, CDT-869).
# Sourced, never run. The caller owns its paths, its gates, and its rows; this
# file owns the four readings three lanes would otherwise copy: the CSS
# declaration dump, the two byte-only PNG readings, and the pinned capture run.
#
# The caller defines, before the first call:
#   IMAGE      the pinned conformance image (chief-conformance:cdt-714)
#   DOCKER_BIN the sanctioned docker client
#   IO         the lane's container-I/O folder (the capture logs land here)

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
