# Layer A of the CDT-714 checker: one screen vs the live scope.
# The committed parser (SPEC-048 M7): one program, two callers — check.sh
# and web_conformance_layerA_test.go exec this same file (argv only).
# Input files: the reference page, style.css, index.html, app.js.
# Output: TSV rows token <TAB> expected <TAB> actual <TAB> PASS|FAIL.
FILENAME == csspath { cssraw = cssraw $0 "\n"; next }
FILENAME == livepath1 { live = live $0 "\n"; next }
FILENAME == livepath2 { live = live $0 "\n"; next }
{ page = page $0 "\n" }

function trim(v) {
  gsub(/^[ \t\n\r]+/, "", v); gsub(/[ \t\n\r]+$/, "", v); return v
}

# CSS comments: the Go test strips them before every page scan.
function stripComments(s,  i, out, j) {
  out = ""
  while ((i = index(s, "/*")) > 0) {
    out = out substr(s, 1, i - 1)
    s = substr(s, i)
    j = index(s, "*/")
    if (j == 0) { s = "" } else { s = substr(s, j + 2) }
  }
  return out s
}

# layerADecl: one declaration list, one property, cut at the first colon.
function decl(list, want,  a, n, i, p, name) {
  n = split(list, a, ";")
  for (i = 1; i <= n; i++) {
    p = index(a[i], ":")
    if (p == 0) continue
    name = tolower(trim(substr(a[i], 1, p - 1)))
    if (name == tolower(want)) return trim(substr(a[i], p + 1))
  }
  return ""
}

# layerAType: the font size and weight of one declaration list, reading the
# font shorthand when a longhand is absent; the weight precedes the size.
function typeOf(list,  s, w, sh, nf, f, field, p, seen) {
  s = decl(list, "font-size"); w = decl(list, "font-weight")
  sh = decl(list, "font")
  if (sh == "" || (s != "" && w != "")) { TS = s; TW = w; return }
  seen = (s != "")
  nf = split(sh, F, "[ \t\n]+")
  for (f = 1; f <= nf; f++) {
    field = F[f]
    if (field == "") continue
    p = index(field, "/")
    if (p > 0) field = substr(field, 1, p - 1)
    if (seen) break
    if (w == "" && field ~ /^(100|200|300|400|500|600|700|800|900|normal|bold)$/) { w = field; continue }
    if (field ~ /^[0-9.]+(px|rem|em|%)/) { if (s == "") s = field; seen = 1 }
  }
  TS = s; TW = w
}

# layerAColor: hex uppercased and expanded to six digits, else lowercase text.
# The hex length is an explicit test, not a {3,8} interval regex: awk
# implementations disagree on intervals (gawk matches them, mawk does not).
function colorNorm(v,  hex) {
  v = trim(v)
  if (v ~ /^#[0-9A-Fa-f]+$/ && length(v) >= 4 && length(v) <= 9) {
    hex = toupper(substr(v, 2))
    if (length(hex) == 3) hex = substr(hex, 1, 1) substr(hex, 1, 1) substr(hex, 2, 1) substr(hex, 2, 1) substr(hex, 3, 1) substr(hex, 3, 1)
    return "#" hex
  }
  return tolower(v)
}

# normalizeDecl: case and spacing carry no meaning in a CSS value.
function normDecl(v) {
  v = tolower(v)
  gsub(/[ \t\n\r]+/, " ", v)
  sub(/^ /, "", v); sub(/ $/, "", v)
  return v
}

# One family field of a comma list: lowered, trimmed, unquoted.
function familyField(v,  f) {
  f = trim(tolower(v))
  gsub(/^['"]+/, "", f); gsub(/['"]+$/, "", f)
  return f
}

# layerAGeneric: the generic family the artboard list falls back to.
function genericFamily(fam,  n, last) {
  n = split(fam, F, ",")
  last = familyField(F[n])
  if (index(last, "monospace") > 0) return "mono"
  if (index(last, "sans-serif") > 0) return "sans"
  if (index(last, "serif") > 0) return "serif"
  return "sans"
}

# layerAFirstFamily: the first family of a list, unquoted and lowered.
function firstFamily(fam) {
  split(fam, F, ",")
  return familyField(F[1])
}

# layerAEqual: colours as normalized values, families by first family.
function aEqual(tok, e, a) {
  if (e == "" || a == "") return 0
  if (tok == "font-family") return firstFamily(e) == firstFamily(a)
  return colorNorm(e) == colorNorm(a)
}

# layerACssRules: top-level rules only; nested rules ride inside at-rules.
function splitRules(css,  i, len, c, depth, start, brace) {
  nrules = 0
  css = stripComments(css)
  depth = 0; start = 1; brace = -1
  len = length(css)
  for (i = 1; i <= len; i++) {
    c = substr(css, i, 1)
    if (c == "{") { if (depth == 0) brace = i; depth++ }
    else if (c == "}") {
      if (depth == 0) continue
      depth--
      if (depth == 0) {
        nrules++
        rulesSel[nrules] = trim(substr(css, start, brace - start))
        rulesBody[nrules] = substr(css, brace + 1, i - brace - 1)
        start = i + 1
      }
    }
  }
}

# layerASelectorHas: one exact selector inside a comma list.
function selectorHas(list, want,  a, n, i) {
  n = split(list, a, ",")
  for (i = 1; i <= n; i++) if (trim(a[i]) == want) return 1
  return 0
}

# layerAResolve: one var(--token) reference into the shipped :root set.
function resolveVar(value,  name, d) {
  value = trim(value)
  if (value ~ /^var\(/) {
    name = substr(value, 5, length(value) - 5 - 1)
    name = trim(name)
    d = decl(rootBody, name)
    if (d != "") return d
  }
  return value
}

# layerALiveToken: the screen scope first, then the shipped :root set. The
# value lands in LV, the rule it came from in LF.
function liveToken(tok, artfam,  props, np, fb, gen, i, p, d) {
  LV = ""; LF = ""
  if (tok == "background") { split("--bg|background|background-color", P, "|"); np = 3; fb = "--bg" }
  else if (tok == "text") { split("--text|color", P, "|"); np = 2; fb = "--text" }
  else if (tok == "accent") { split("--accent", P, "|"); np = 1; fb = "--accent" }
  else if (tok == "font-family") {
    gen = genericFamily(artfam)
    if (gen == "mono") { split("--mono|font-family", P, "|"); np = 2; fb = "--mono" }
    else if (gen == "serif") { split("font-family", P, "|"); np = 1; fb = "" }
    else { split("--sans|font-family", P, "|"); np = 2; fb = "--sans" }
  }
  else return
  for (i = 1; i <= nrules; i++) {
    if (substr(rulesSel[i], 1, 1) == "@") continue
    if (!selectorHas(rulesSel[i], scope)) continue
    for (p = 1; p <= np; p++) {
      d = decl(rulesBody[i], P[p])
      if (d == "") continue
      LV = resolveVar(d); LF = scope " " P[p]; return
    }
  }
  if (fb == "") { LV = ""; LF = "the live scope carries no such token"; return }
  d = decl(rootBody, fb)
  if (d == "") { LV = ""; LF = ":root carries no " fb; return }
  LV = resolveVar(d); LF = ":root " fb
}

# layerALiveRoleDecl: what the live scope declares for a marked role.
function liveRoleDecl(role, prop,  compound, i, d) {
  compound = scope " [data-conf=\"" role "\"]"
  for (i = 1; i <= nrules; i++) {
    if (substr(rulesSel[i], 1, 1) == "@") continue
    if (!selectorHas(rulesSel[i], compound)) continue
    d = decl(rulesBody[i], prop)
    if (d != "") return d
  }
  return ""
}

function attrOf(tag, name,  key, p, rest) {
  key = name "=\""
  p = index(tag, key)
  if (p == 0) return ""
  rest = substr(tag, p + length(key))
  return substr(rest, 1, index(rest, "\"") - 1)
}

function emit(token, expected, actual, pass) {
  printf "%s\t%s\t%s\t%s\n", token, expected, actual, (pass ? "PASS" : "FAIL")
}

END {
  page = stripComments(page)

  # body{...} and a{color:...} are line-anchored in the flattened page.
  accent = ""; n = split(page, PL, "\n")
  for (i = 1; i <= n; i++) {
    L = PL[i]
    if (bodyDecl == "" && match(L, /^body\{[^}]*\}/)) bodyDecl = substr(L, 6, index(L, "}") - 6)
    if (accent == "" && match(L, /^a\{color:#[0-9A-Fa-f]+\}/)) {
      hex = substr(L, 10, RLENGTH - 10)
      if (length(hex) >= 3 && length(hex) <= 8) accent = "#" hex
    }
  }
  if (accent == "") accent = "none"

  # the page's own class rules, last one wins
  scan = page
  while (match(scan, /\.[a-zA-Z][a-zA-Z0-9_-]*\{[^}]*\}/)) {
    rule = substr(scan, RSTART, RLENGTH)
    b = index(rule, "{")
    classRules[substr(rule, 2, b - 2)] = substr(rule, b + 1, length(rule) - b - 1)
    scan = substr(scan, RSTART + RLENGTH)
  }

  # every data-conf element in document order; class rules first, inline wins
  scan = page; nelem = 0; sawRoot = 0; viewRootStyle = ""
  while (match(scan, /<[a-zA-Z][^>]*data-conf="[^"]+"[^>]*>/)) {
    tag = substr(scan, RSTART, RLENGTH)
    role = attrOf(tag, "data-conf")
    styleAttr = attrOf(tag, "style"); classAttr = attrOf(tag, "class")
    size = ""; weight = ""
    nc = split(classAttr, CLS, "[ \t\r\n]+")
    for (ci = 1; ci <= nc; ci++) {
      if (CLS[ci] == "") continue
      typeOf(classRules[CLS[ci]])
      if (TS != "") size = TS
      if (TW != "") weight = TW
    }
    typeOf(styleAttr)
    if (TS != "") size = TS
    if (TW != "") weight = TW
    if (role == "view-root" && !sawRoot) { sawRoot = 1; viewRootStyle = styleAttr }
    nelem++
    erole[nelem] = role; esize[nelem] = size; eweight[nelem] = weight
    scan = substr(scan, RSTART + RLENGTH)
  }
  if (!sawRoot) {
    emit("view-root", "data-conf=\"view-root\" in the reference page", "absent: the artboard scope is unparsable", 0)
    exit 0
  }

  # the tokens off the page, with the declaration each came from
  artbg = decl(bodyDecl, "background"); bgSrc = "body{background}"
  if (artbg == "") { artbg = decl(viewRootStyle, "background"); bgSrc = "view-root{background}" }
  arttext = decl(viewRootStyle, "color"); textSrc = "view-root{color}"
  if (arttext == "") { arttext = decl(bodyDecl, "color"); textSrc = "body{color}" }
  artfam = decl(viewRootStyle, "font-family"); famSrc = "view-root{font-family}"
  if (artfam == "") { artfam = decl(bodyDecl, "font-family"); famSrc = "body{font-family}" }

  # the live stylesheet: top-level rules plus the raw :root token block
  splitRules(cssraw)
  p = index(cssraw, ":root {")
  if (p > 0) {
    tail = substr(cssraw, p)
    rootBody = substr(tail, 8, index(tail, "}") - 8)
  } else {
    emit(":root", "the shipped stylesheet carries a :root token block", "absent from style.css", 0)
  }

  liveToken("background", artfam)
  emit("background", artbg " (" bgSrc ")", LV " (" LF ")", aEqual("background", artbg, LV))
  liveToken("accent", artfam)
  emit("accent", accent " (a{color})", LV " (" LF ")", aEqual("accent", accent, LV))
  liveToken("text", artfam)
  emit("text", arttext " (" textSrc ")", LV " (" LF ")", aEqual("text", arttext, LV))
  liveToken("font-family", artfam)
  emit("font-family", artfam " (" famSrc ")", LV " (" LF ")", aEqual("font-family", artfam, LV))

  # one entry per role, first declared size and weight kept (the generator
  # stamps the same declarations on every instance of a role)
  nrtype = 0
  for (e = 1; e <= nelem; e++) {
    at = 0
    for (t = 1; t <= nrtype; t++) if (trole[t] == erole[e]) { at = t; break }
    if (at == 0) {
      nrtype++
      trole[nrtype] = erole[e]; tsize[nrtype] = esize[e]; tweight[nrtype] = eweight[e]
    } else {
      if (tsize[at] == "") tsize[at] = esize[e]
      if (tweight[at] == "") tweight[at] = eweight[e]
    }
  }
  for (t = 2; t <= nrtype; t++) {
    kr = trole[t]; ks = tsize[t]; kw = tweight[t]
    for (j = t - 1; j >= 1 && trole[j] > kr; j--) {
      trole[j + 1] = trole[j]; tsize[j + 1] = tsize[j]; tweight[j + 1] = tweight[j]
    }
    trole[j + 1] = kr; tsize[j + 1] = ks; tweight[j + 1] = kw
  }

  # one anchor row per role (M2), then a type row per declared property;
  # the live marker of each role is read once and reused by the type rows
  for (t = 1; t <= nrtype; t++) {
    r = trole[t]
    marked[t] = (index(live, "data-conf=\"" r "\"") > 0)
    emit(r ":data-conf", "data-conf=\"" r "\" in the live templates", (marked[t] ? "marked" : "absent from index.html and app.js"), marked[t])
  }
  for (t = 1; t <= nrtype; t++) {
    r = trole[t]; mk = marked[t]
    if (tsize[t] != "") {
      d = liveRoleDecl(r, "font-size")
      act = (mk ? (d == "" ? "the live scope declares no value" : d) : "role not marked in the live markup")
      emit(r ":font-size", tsize[t] " (" screen ".html)", act, (mk && normDecl(tsize[t]) == normDecl(d)))
    }
    if (tweight[t] != "") {
      d = liveRoleDecl(r, "font-weight")
      act = (mk ? (d == "" ? "the live scope declares no value" : d) : "role not marked in the live markup")
      emit(r ":font-weight", tweight[t] " (" screen ".html)", act, (mk && normDecl(tweight[t]) == normDecl(d)))
    }
  }
}
