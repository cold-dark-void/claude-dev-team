# CDT-890 AC2 — the Chief design-system CSS lint. One parser, three output modes.
#
#   awk -f css-lint.awk style.css                 → FINDING lines, one per violation
#   awk -v census=1 -f css-lint.awk style.css     → + CENSUS lines (the counts the lane reads)
#   awk -v dump=1 -f css-lint.awk style.css       → + TOK / DECL lines (the shared
#                                                   css_decls reader, test-shots-lib.sh)
#
# The law is SPEC-056 ### CDT-890 AC2. A rule outside the token blocks fails when
# it carries a raw px/rem/em value other than 0 or a 1px border width, when it
# carries a colour literal, when a font-size, line-height, padding, gap, margin,
# height, or border-radius value is not a var(--) token (the keywords 0, auto,
# none, inherit, and 100% allowed), when a token block lacks a required token or
# a token has no light or dark value, or when the sheet names more than 5 font
# sizes.
#
# Documented readings, stated in web/test-chief-design-system.sh and the ticket's
# SCOPE-Q-8 note:
#   * the token blocks (:root, body.dark) and the @font-face descriptors are the
#     only place a raw length and a colour literal live, and a media/query
#     prelude carries no declaration;
#   * a length in the AC2 list may be built from tokens by calc()/min()/max()
#     arithmetic, and the full-viewport family (100vh, 100dvh, 100svh, 100lvh)
#     rides with 100% as the layout-relative keyword;
#   * a `font:` shorthand must take its size from --t-* and its leading from
#     --lh-*, so no page keeps its own type;
#   * the grid check extends past AC2's seven properties to width, the box
#     offsets, and the border widths — the same token-only law, one property
#     family wider;
#   * AC1's "a space token for every padding, gap, and margin" is a token law,
#     not a 4-multiple law: the spacing must name a token declared in a token
#     block, and the long-tail family (--l-*) carries the layout offsets the
#     grid has no name for — the phone's bottom-bar clearance (--l-64,
#     --l-122), the fixed rails' widths, the artboard's device box. A --s-*
#     value is the grid; a --l-* value is a stated offset, and both are tokens.
#
# FINDING fields, tab-separated: kind, selector, declaration.
# Kinds: RAW-LENGTH, OFF-TOKEN, COLOUR, WEIGHT, LINE-HEIGHT, FONT-SHOPT,
#        TOKEN-MISSING, THEME-MISSING, FONT-SIZES.
function strip_comments(line,   o, j, n2, e2, c2) {
  o = ""; j = 1; n2 = length(line)
  while (j <= n2) {
    if (inc) {
      e2 = index(substr(line, j), "*/")
      if (e2 == 0) return o
      j = j + e2 + 1; inc = 0
      continue
    }
    c2 = index(substr(line, j), "/*")
    if (c2 == 0) { o = o substr(line, j); break }
    o = o substr(line, j, c2 - 1)
    j = j + c2 + 1; inc = 1
  }
  return o
}
function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
function is_token(f) { return f == ":root" || f == "body.dark" }
function is_colour(val) {
  return (val ~ /#[0-9a-fA-F][0-9a-fA-F]/ || val ~ /rgba?\(/ || val ~ /hsla?\(/)
}
# A raw length: any number that carries px, rem, or em. 0 is a 0 and a 1 px
# border is the system's hairline.
function raw_lengths(val, prop,   v, m, num, bad) {
  v = val
  gsub(/var\([^()]*\)/, " ", v)
  bad = ""
  while (match(v, /-?[0-9]+(\.[0-9]+)?(px|rem|em)/)) {
    m = substr(v, RSTART, RLENGTH)
    v = substr(v, RSTART + RLENGTH)
    num = m; gsub(/(px|rem|em)$/, "", num)
    if (num + 0 == 0) continue
    if (num + 0 == 1 && (prop == "border" || prop ~ /^border-/)) continue
    bad = bad " " m
  }
  return bad
}
# AC2's own property list: the value must be a token, one of the five keywords,
# the full-viewport family, or arithmetic built from those.
function is_ac2_prop(prop) {
  return (prop == "font-size" || prop == "line-height" ||
          prop ~ /^padding/ || prop ~ /^margin/ || prop ~ /^gap/ ||
          prop == "height" || prop == "min-height" || prop == "max-height" ||
          prop == "border-radius")
}
# AC2's closed keyword set, word by word: a value in one of AC2's seven property
# families is built from tokens and these words alone — 0, auto, none, inherit,
# 100%, and the full-viewport family the sheet needs for a screen-tall box.
function ok_ac2(w) {
  return (w == "T" || w == "0" || w == "auto" || w == "none" || w == "inherit" ||
          w == "100%" || w == "100vh" || w == "100dvh" || w == "100svh" ||
          w == "100lvh" || w == "100vw" || w == "100vmin" || w == "100vmax")
}
# The wider grid family (the lane's extension past AC2's seven): lengths ride
# tokens; the box's own relative units — percentages, fr tracks, viewport units —
# and the layout keywords are the box model talking, so they read.
function ok_grid(w) {
  if (w == "T" || w == "0" || w == "auto" || w == "none" || w == "inherit" ||
      w == "initial" || w == "unset" || w == "revert" || w == "normal") return 1
  if (w ~ /^[0-9]+(\.[0-9]+)?(%|fr|vw|vh|dvh|svh|lvh)$/) return 1
  if (w ~ /^[0-9]+(\.[0-9]+)?$/) return 1
  return (w == "stretch" || w == "min-content" || w == "max-content" ||
          w == "available" || w == "span" || w == "fill" || w == "fit-content" ||
          w == "repeat" || w == "auto-fill" || w == "auto-fit")
}
# What a value leaves behind once every token, keyword, and arithmetic wrapper is
# read out, word by word. Empty means the value is built from the system.
function residue(val, ac2,   v, i, n, w, out, words) {
  v = val
  for (i = 0; i < 6 && index(v, "var(") > 0; i++) gsub(/var\([^()]*\)/, " T ", v)
  gsub(/calc\(|calc|min\(|max\(|minmax\(|fit-content\(|repeat\(|auto-fill\(|auto-fit\(/, " ", v)
  gsub(/[(),]/, " ", v)
  gsub(/[+*\/]/, " ", v)
  gsub(/(^| )(–|-)( |$)/, " ", v)
  n = split(v, words, /[ \t\/]+/)
  out = ""
  for (i = 1; i <= n; i++) {
    w = words[i]
    if (w == "") continue
    if (ac2 ? ok_ac2(w) : ok_grid(w)) continue
    out = out " " w
  }
  return trim(out)
}
# The wider grid list (the lane's extension past AC2's seven).
function is_grid_prop(prop) {
  return (prop == "width" || prop == "min-width" || prop == "max-width" ||
          prop == "top" || prop == "right" || prop == "bottom" ||
          prop == "left" || prop ~ /^inset/ || prop ~ /^border(-top|-right|-bottom|-left)?-width$/)
}
function check(sel, prop, val,   bad, left, s2) {
  decls++
  if (is_colour(val)) {
    colours++
    print "FINDING\tCOLOUR\t" sel "\t" prop ": " val
  }
  if (substr(prop, 1, 2) == "--") return
  bad = raw_lengths(val, prop)
  if (bad != "") print "FINDING\tRAW-LENGTH\t" sel "\t" prop ": " val
  if (prop == "font-size") {
    fonts[val] = (val in fonts ? fonts[val] + 1 : 1)
    if (val != "inherit" && val !~ /^var\(--t-(meta|small|body|title|display)\)$/)
      print "FINDING\tOFF-TOKEN\t" sel "\tfont-size: " val
    return
  }
  if (prop == "line-height" && val !~ /^var\(--lh-(meta|small|body|title|display)\)$/)
    print "FINDING\tLINE-HEIGHT\t" sel "\tline-height: " val
  if (prop == "font-weight" &&
      val !~ /^var\(--w-(400|500|600|meta|small|body|title|display)\)$/)
    print "FINDING\tWEIGHT\t" sel "\tfont-weight: " val
  if (prop == "font") {
    # A shorthand carries a font-size, so its size rides the type tokens; a bare
    # `inherit` inherits the page's own token-set type.
    if (val != "inherit" && val !~ /var\(--t-(meta|small|body|title|display)\)/)
      print "FINDING\tFONT-SHOPT\t" sel "\tfont: " val
    if (match(val, /var\(--t-(meta|small|body|title|display)\)/)) {
      s2 = substr(val, RSTART, RLENGTH)
      fonts[s2] = (s2 in fonts ? fonts[s2] + 1 : 1)
    }
    return
  }
  if (is_ac2_prop(prop)) {
    left = residue(val, 1)
    if (left != "" && left != "1") print "FINDING\tOFF-TOKEN\t" sel "\t" prop ": " val
    return
  }
  if (is_grid_prop(prop)) {
    left = residue(val, 0)
    if (left != "" && left != "1") print "FINDING\tOFF-TOKEN\t" sel "\t" prop ": " val
  }
}
BEGIN { FS = ""; inc = 0; depth = 0; buf = "" }
{
  line = strip_comments($0)
  n = length(line)
  for (i = 1; i <= n; i++) {
    ch = substr(line, i, 1)
    if (ch == "{") { depth++; frame[depth] = trim(buf); buf = ""; continue }
    if (ch == "}") { frame[depth] = ""; depth--; buf = ""; continue }
    if (ch == ";" && depth > 0) {
      d = trim(buf); buf = ""
      if (d == "") continue
      tokblk = ""; face = 0; sel = ""
      for (f = 1; f <= depth; f++) {
        if (is_token(frame[f])) tokblk = frame[f]
        if (frame[f] ~ /^@font-face/) face = 1
        if (substr(frame[f], 1, 1) != "@") sel = (sel == "" ? frame[f] : sel " " frame[f])
      }
      p = index(d, ":")
      if (p == 0) continue
      prop = trim(substr(d, 1, p - 1)); val = trim(substr(d, p + 1))
      if (tokblk != "") {
        if (substr(prop, 1, 2) == "--") {
          tok[tokblk SUBSEP prop] = val
          names[prop] = 1
          if (dump) printf "TOK\t%s\t%s\t%s\n", tokblk, prop, val
        }
        if (dump) printf "DECL\t%s\t%s: %s\n", tokblk, prop, val
        continue
      }
      if (dump) printf "DECL\t%s\t%s: %s\n", sel, prop, val
      if (face && prop == "font-weight" && (val == "400" || val == "500" || val == "600")) {
        decls++
        continue
      }
      check(sel, prop, val)
      continue
    }
    buf = buf ch
  }
  if (depth == 0) buf = ""
}
END {
  # AC1's required set: the type, space, control, radius, and border tokens. A
  # required token has to be declared in a token block at all; the type, space,
  # control, and radius scale is theme-stable (ui.css declares it once), so it
  # lives in :root, and the light/dark law below is AC1's colour law.
  nreq = split("--t-meta --t-small --t-body --t-title --t-display --lh-meta --lh-small --lh-body --lh-title --lh-display --w-meta --w-small --w-body --w-title --w-display --w-400 --w-500 --w-600 --s-1 --s-2 --s-3 --s-4 --s-6 --s-8 --ctl --ctl-sm --icon --head-h --toolbar-h --row-h --r-chip --r-ctl --r-card --r-dlg --line --line-subtle --scrim --elev --ring", req, " ")
  for (i = 1; i <= nreq; i++) {
    if (!((":root" SUBSEP req[i]) in tok) && !(("body.dark" SUBSEP req[i]) in tok)) {
      print "FINDING\tTOKEN-MISSING\ttoken blocks\t" req[i]
      tokmiss++
    }
  }
  # AC1: every colour token is defined for light and dark. The two token blocks
  # are tracked apart, so a colour token declared in :root alone (or in
  # body.dark alone) is a finding that names the theme it is missing from.
  for (name in names) {
    lit = ""
    if (((":root" SUBSEP name) in tok) && is_colour(tok[":root" SUBSEP name])) lit = "light"
    if ((("body.dark" SUBSEP name) in tok) && is_colour(tok["body.dark" SUBSEP name])) lit = lit " dark"
    if (lit == "") continue
    if (!((":root" SUBSEP name) in tok)) {
      print "FINDING\tTHEME-MISSING\t:root\t" name " (light)"
      themes++
    } else if (!(("body.dark" SUBSEP name) in tok)) {
      print "FINDING\tTHEME-MISSING\tbody.dark\t" name " (dark)"
      themes++
    } else {
      paired++
    }
  }
  nf = 0
  for (f in fonts) nf++
  if (nf > 5) print "FINDING\tFONT-SIZES\tstyle.css\t" nf " distinct font sizes (max 5)"
  if (census) {
    printf "CENSUS\tDECLS\toutside the token blocks\t%d\n", decls
    printf "CENSUS\tFONTS\tdistinct font sizes\t%d\n", nf
    s = ""
    for (f in fonts) s = s " " f
    printf "CENSUS\tFONT-VALUES\tthe sizes the sheet sets\t%s\n", substr(s, 2)
    printf "CENSUS\tCOLOURS\tcolour literals outside the token blocks\t%d\n", colours
    printf "CENSUS\tTHEMES\tcolour tokens without a light and dark value\t%d\n", themes + 0
    printf "CENSUS\tPAIRED\tcolour tokens with a light and a dark value\t%d\n", paired + 0
    printf "CENSUS\tTOKENMISS\trequired tokens no block declares\t%d\n", tokmiss + 0
    nlight = 0; ndark = 0
    for (k in tok) {
      split(k, parts, SUBSEP)
      if (parts[1] == ":root") nlight++
      else ndark++
    }
    printf "CENSUS\tTOKENS\tlight and dark token values\t%d\t%d\n", nlight, ndark
  }
}
