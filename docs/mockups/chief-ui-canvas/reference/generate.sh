#!/bin/sh
# CDT-714 T2 — flatten the Penpot-export artboards into committed reference pages.
#
# The boards speak the Penpot export mini-language: <x-dc>, <helmet>,
# <sc-for list="{{x}}" as="i" hint-placeholder-count="N">, <sc-if value="{{x}}"
# hint-placeholder-val="{{ true }}">, {{path}} bindings, and a per-board
# renderVals(). The data is pure literals (verified by the CDT-714 T0 spike);
# four boards build it through pure local helper closures — Console r(),
# Kanban card(), Main mk() + const S, Timeline lane() + const T — which this
# script macro-inlines positionally. No JS runtime: sh + awk only.
#
# Output: one static page per board, byte-stable across runs. Each page
# injects data-conf="<role>" on measured elements per the per-screen role
# table below — the single owner of the SPEC-048 M2 role vocabulary; epic
# children add the same roles to the live markup.
#
# Fonts: the helmet's Google Fonts link is replaced by a local @font-face
# block pointing at reference/fonts/ (repo-local OFL woff2 only). The
# repo-local set covers every helmet family: Inter and JetBrains Mono
# (regular + bold) plus the CDT-715-C1 latin subsets — Fraunces, Space
# Grotesk, and IBM Plex Mono (regular + medium). No page falls back to a
# container font on either measured side of the conformance diff.
#
# Usage: generate.sh [--check] [--out DIR]
#   --check   regenerate into a temp dir under ${TMPDIR:-/tmp} and diff against
#             the committed pages; exit 0 when byte-identical, 1 otherwise.
#   --out DIR write pages into DIR instead of this script's directory.
set -eu
LC_ALL=C; export LC_ALL

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
CANVAS_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

OUT_DIR=$SCRIPT_DIR
CHECK=0
while [ $# -gt 0 ]; do
    case $1 in
        --check) CHECK=1; shift ;;
        --out) [ $# -ge 2 ] || { printf 'usage error: --out needs a directory\n' >&2; exit 2; }; OUT_DIR=$2; shift 2 ;;
        *) printf 'usage error: unknown argument %s\n' "$1" >&2; exit 2 ;;
    esac
done

SCREENS='Main Console Kanban Timeline ChatFirst RunDetail Palette Mobile Calm Triage'

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/chief-ui-reference.XXXXXX")
PAGES_DIR=$TMP_DIR/pages
mkdir -p "$PAGES_DIR"
cleanup() { rm -rf -- "$TMP_DIR"; }
trap cleanup EXIT INT TERM

# ---------------------------------------------------------------- role table --
# Per-screen data-conf roles (SPEC-048 M2). First line: the vocabulary.
# Remaining lines: role|literal-pattern. Each pattern must match at least one
# produced line; a line may carry only one role. Roles repeat across screens
# where the element repeats.
#
# CDT-763-C12 ruling R1: the vocabulary also carries the C5-C11 content
# roles — the regions the epic's screen children must render against the
# restored boards (each child record's gap list). They measure ref-only
# until the owning child lands its live marker, so the checker sees a
# mockup region the live page lacks instead of skipping it. The boards
# stay byte-identical (pin 838b041); only the stamps move. Regions whose
# content sits inside an already-measured region (the Main needs badge in
# sidebar-link, the Console status icons and Calm verb rows) stay text-gate
# coverage: their line already carries a region stamp, and one line cannot
# carry two roles.
ROLES_Main='view-root sidebar board-table run-row status-pill selected-run primary-action run-log sidebar-link logo version filter-pill ticket-id steer-field
view-root|min-height:820px;font-family:Inter,sans-serif;color:#1B1F27;display:flex;flex-wrap:wrap
logo|<div style="width:28px;height:28px;border-radius:8px;background:#3451D1
version|<span class="mono" style="margin-left:auto;color:#5B6372">v2.2.3</span>
filter-pill|<button class="btn" style="height:30px;border-radius:15px;
ticket-id|<input placeholder="Ticket id, e.g. CDT-600"
steer-field|<textarea rows="2"
sidebar|<nav aria-label="Main"
sidebar-link|<a href="#" style="text-decoration:none;color:
board-table|<section aria-label="Run board"
run-row|class="row" style="background:
status-pill|<span style="display:inline-flex;align-items:center;gap:6px;background:
selected-run|<aside aria-label="Selected run"
primary-action|<button class="btn btn-primary">Run ticket</button>
run-log|background:#0F1420;color:#C9D3E6'
ROLES_Console='view-root console-header run-row selected-run journal-row command-input console-status session-tail
view-root|min-height:820px;background:#0B0E14;color:#C8D0E0;font-family:'"'"'JetBrains Mono'"'"',monospace;font-size:12.5px;display:flex;flex-direction:column
console-status|<span style="display:flex;gap:14px;margin-left:auto;flex-wrap:wrap">
session-tail|<div style="color:#A9B3C6;white-space:pre-line">
console-header|<header style="display:flex;flex-wrap:wrap;align-items:center;gap:16px;padding:12px 20px
run-row|grid-template-columns:22px minmax(0,2fr) minmax(0,1.1fr) minmax(0,.8fr) minmax(0,.6fr) minmax(0,.6fr);gap:10px;padding:9px 20px
selected-run|<span style="color:#EEF2FA;font-weight:700">
journal-row|<div><span style="color:#5D6578">
command-input|<input value="run CDT-670 --autopilot=auto --host claude"'
ROLES_Kanban='view-root kanban-col kanban-card card-progress card-action kanban-filter
view-root|min-height:820px;font-family:Inter,sans-serif;color:#22201C;padding:28px 32px
kanban-filter|<button class="chip">Host: any</button>
kanban-filter|<button class="chip">Workflow: any</button>
kanban-col|<section aria-label="
kanban-card|<article style="background:#fff;border-radius:12px;padding:14px
card-progress|<div style="height:6px;background:#ECE9E2
card-action|<div style="display:flex;gap:6px"><button class="chip" style="height:28px">'
ROLES_Timeline='view-root timeline-table timeline-bar selected-run step-track timeline-title timeline-head timeline-toggle timeline-nextup
view-root|min-height:820px;font-family:Inter,sans-serif;color:#1D1A2B;padding:28px 32px
timeline-title|<h1 style="margin:0;font-size:24px;font-weight:700;letter-spacing:-.01em">Today</h1>
timeline-head|<span style="color:#5F5A74;font-size:14px">Wed 25 Nov · 6 runs · 1 node</span>
timeline-toggle|<div style="margin-left:auto;display:flex;gap:4px;background:#F3F1F9;border-radius:10px;padding:4px">
timeline-nextup|<div style="border:1px solid #ECEAF3;border-radius:14px;padding:18px;display:flex;flex-direction:column;gap:8px;font-size:13px">
timeline-table|<section aria-label="Timeline"
timeline-bar|position:absolute;top:14px;height:24px;left:
selected-run|<div style="grid-column:span 2;border:1px solid #ECEAF3;border-radius:14px;padding:18px
step-track|<ol style="margin:16px 0 0;padding:0;list-style:none'
ROLES_ChatFirst='view-root chat-thread chat-message notice-card chat-input run-list-item
view-root|min-height:820px;font-family:Inter,sans-serif;color:#1F2420;display:flex;flex-wrap:wrap
chat-thread|<div style="flex:1;padding:24px 28px;display:flex;flex-direction:column;gap:16px;max-width:760px
chat-message|align-self:flex-end;background:#1F2420
chat-message|background:#F4F5F2;border-radius:16px 16px 16px 4px
notice-card|<article style="border:1px solid #E3E5DF;border-radius:14px;padding:14px
chat-input|<form style="padding:16px 28px 24px
run-list-item|<div style="background:#fff;border:1px solid #E3E5DF;border-radius:12px;padding:12px 14px'
ROLES_RunDetail='view-root detail-header fact-card journal-row session-output session-input detail-title detail-resume
view-root|min-height:820px;font-family:Inter,sans-serif;color:#18181B;padding:24px 32px
detail-title|<h1 style="margin:0;font-size:22px;font-weight:700">
detail-resume|<button class="a" style="background:#18181B;color:#fff;border-color:#18181B">Resume</button>
detail-header|<header style="display:flex;flex-wrap:wrap;gap:16px;align-items:flex-start;background:#fff
fact-card|<div style="background:#fff;border:1px solid #E7E7EA;border-radius:12px;padding:14px 16px
journal-row|<li style="display:grid;grid-template-columns:16px 64px
session-output|<section aria-label="Session output"
session-input|<label style="display:flex;gap:8px;align-items:center;background:#1C1C1F'
ROLES_Palette='view-root palette-dialog palette-input palette-item action-row
view-root|min-height:820px;font-family:Inter,sans-serif;color:#E4E4EA;background:#16161A;position:relative;overflow:hidden
palette-dialog|<section role="dialog"
palette-input|<input value="run cdt-6"
palette-item|monospace;color:#A5B4FC">
action-row|<span style="width:22px;height:22px;border-radius:6px;background:'
ROLES_Mobile='view-root card run-status-dot primary-action mobile-head need-badge
view-root|width:390px;height:844px;box-sizing:border-box;background:#F5F5F7
mobile-head|<h1 style="margin:0;font-size:30px;font-weight:700;letter-spacing:-.02em">Runs</h1>
need-badge|<span style="margin-left:auto;background:#FEE2E2;color:#991B1B;border-radius:999px;padding:4px 10px;font-size:12px;font-weight:600">2 need you</span>
card|<article style="background:#111114
card|<a href="#" style="text-decoration:none;color:#111114;background:#fff
run-status-dot|<span style="width:8px;height:8px;border-radius:50%;background:#FBBF24">
run-status-dot|<span style="width:10px;height:10px;border-radius:50%;background:
primary-action|<button class="m" style="width:100%;background:#4F46E5;color:#fff">'
ROLES_Calm='view-root run-action-row done-chip working-panel calm-progress calm-next
view-root|min-height:820px;font-family:Inter,sans-serif;color:#23211D;padding:48px 56px
working-panel|<section aria-label="Working now" style="background:#E8EFF1;border-radius:20px;padding:28px
calm-progress|<div style="height:8px;background:#CFDDE1;border-radius:4px;margin-top:6px">
calm-next|<div style="font-size:13px;color:#425157">Next:
run-action-row|padding-top:16px;border-top:1px solid #EFEBE3
done-chip|<div style="background:#fff;border-radius:14px;padding:12px 16px;font-size:14px'
ROLES_Triage='view-root inbox-item triage-question choice-card haltpanel-log
view-root|min-height:820px;font-family:Inter,sans-serif;color:#18181B;display:flex;flex-wrap:wrap
inbox-item|padding:14px 20px;border-top:1px solid #F4F4F5;background:
triage-question|<h2 style="margin:0;font-size:24px;font-weight:700;line-height:1.25">
choice-card|<button style="text-align:left;border:1px solid
haltpanel-log|background:#0C0C0E;color:#D4D4D8'

FONT_NOTE='/* Local OFL fonts (reference/fonts/). Repo-local set: Inter (regular, bold),
   JetBrains Mono (regular, bold), Fraunces, Space Grotesk, and IBM Plex Mono
   (regular, medium) — every helmet family resolves to a bundled woff2 on
   both measured sides of the conformance diff. */'

die() { printf 'generate.sh: %s\n' "$*" >&2; exit 1; }

# font_block BOARD-FILE — @font-face rules for the families the board's helmet
# loads, in helmet order (deduplicated). Every helmet family is in the
# repo-local OFL set, so no page keeps a font fallback.
font_block() {
    _fams=$(sed -n '/^<helmet>$/,/^<\/helmet>$/p' "$1" \
        | grep -o 'family=[^&">]*' | sed 's/^family=//' | tr '+' ' ' | sed 's/:.*$//' \
        | awk '!seen[$0]++')
    printf '%s\n' "$FONT_NOTE"
    printf '%s\n' "$_fams" | while IFS= read -r family; do
        [ -n "$family" ] || continue
        case $family in
            Inter)
                printf '@font-face{font-family:Inter;font-style:normal;font-weight:400;src:url("fonts/inter-regular.woff2") format("woff2")}\n'
                printf '@font-face{font-family:Inter;font-style:normal;font-weight:700;src:url("fonts/inter-bold.woff2") format("woff2")}\n'
                ;;
            'JetBrains Mono')
                printf '@font-face{font-family:%s;font-style:normal;font-weight:400;src:url("fonts/jetbrains-mono-regular.woff2") format("woff2")}\n' "'JetBrains Mono'"
                printf '@font-face{font-family:%s;font-style:normal;font-weight:700;src:url("fonts/jetbrains-mono-bold.woff2") format("woff2")}\n' "'JetBrains Mono'"
                ;;
            Fraunces)
                printf '@font-face{font-family:Fraunces;font-style:normal;font-weight:500 600;src:url("fonts/fraunces-latin.woff2") format("woff2")}\n'
                ;;
            'Space Grotesk')
                printf '@font-face{font-family:%s;font-style:normal;font-weight:500 700;src:url("fonts/space-grotesk-latin.woff2") format("woff2")}\n' "'Space Grotesk'"
                ;;
            'IBM Plex Mono')
                printf '@font-face{font-family:%s;font-style:normal;font-weight:400;src:url("fonts/ibm-plex-mono-regular.woff2") format("woff2")}\n' "'IBM Plex Mono'"
                printf '@font-face{font-family:%s;font-style:normal;font-weight:500;src:url("fonts/ibm-plex-mono-medium.woff2") format("woff2")}\n' "'IBM Plex Mono'"
                ;;
            *)
                printf '/* %s: no repo-local OFL file; container fallback applies */\n' "$family"
                ;;
        esac
    done
}

# ---------------------------------------------------------------- pass 1 awk --
# Parses the board's data block into the bindings protocol (TAB-separated):
#   A <key> <count>                  list with <count> items
#   I <key> <idx> <field> <value>    item field; empty field = scalar item
#   I <key> <idx> <field> @L:<key2>  item field that is a nested list
cat > "$TMP_DIR/pass1.awk" <<'AWKPASS1'
function fail(m) { printf "pass1: %s\n", m > "/dev/stderr"; exit 1 }
# scope: loop/helper variables (stack)
function scope_set(k, v) { nscope++; sname[nscope] = k; sval[nscope] = v }
function scope_get(k,    i) { for (i = nscope; i >= 1; i--) if (sname[i] == k) return sval[i]; return "" }
function scope_save(    i, s) { s = nscope; for (i = 1; i <= nscope; i++) s = s "\036" sname[i] "\036" sval[i]; return s }
function scope_restore(s,    a, nn, i) { split(s, a, "\036"); nn = a[1] + 0; nscope = nn; for (i = 1; i <= nn; i++) { sname[i] = a[2 * i]; sval[i] = a[2 * i + 1] } }
# tokenizer over src/pos
function init(s) { src = s; n = length(s); pos = 1 }
function skipspace() { while (pos <= n && substr(src, pos, 1) ~ /[ \t\n]/) pos++ }
function peekc() { skipspace(); return (pos <= n) ? substr(src, pos, 1) : "" }
function adv() { pos++ }
function expect(c) { if (peekc() != c) fail("expected '" c "' near: " substr(src, pos, 60)); adv() }
function accept(c) { if (peekc() == c) { adv(); return 1 } return 0 }
function ident(   c, w) {
    skipspace(); w = ""
    while (pos <= n) { c = substr(src, pos, 1); if (c ~ /^[A-Za-z0-9_$]/) { w = w c; pos++ } else break }
    return w
}
function strval(   c, s) {
    expect("'"); s = ""
    while (pos <= n) { c = substr(src, pos, 1); pos++
        if (c == "\\") { if (pos <= n) { s = s substr(src, pos, 1); pos++ } }
        else if (c == "'") return s
        else s = s c }
    fail("unterminated string literal")
}
# balanced {...} capture from the current "{" (quote-aware)
function capture_braces(   depth, out, c, instr) {
    expect("{"); depth = 1; out = ""; instr = 0
    while (pos <= n) { c = substr(src, pos, 1); pos++
        if (instr) { out = out c; if (c == "\\") { out = out substr(src, pos, 1); pos++ } else if (c == "'") instr = 0 }
        else {
            if (c == "'") instr = 1
            else if (c == "{") depth++
            else if (c == "}") { depth--; if (!depth) return out }
            out = out c
        } }
    fail("unbalanced braces")
}
# scalar value: 'lit' | number | true/false | NAME.key | NAME[k][i] | ternary
function evalscalar(   c, w, k2, a, b) {
    c = peekc()
    if (c == "'") return strval()
    if (c == "\"" || c == "`") fail("unsupported string quote near: " substr(src, pos, 40))
    w = ident()
    if (w == "") fail("expected value near: " substr(src, pos, 60))
    if (w == "true" || w == "false") return w
    if (w ~ /^[0-9]+(\.[0-9]+)?%?$/) return w
    c = peekc()
    if (c == ".") { adv(); k2 = ident(); return ext[w "." k2] }
    if (c == "[") {
        adv(); k2 = evalscalar(); expect("]")
        if (peekc() != "[") fail("extern array without index: " w)
        adv(); a = evalscalar(); expect("]")
        return extarr[w "\036" k2 "\036" a]
    }
    if (c == "?") { adv(); a = strval(); expect(":"); b = strval(); return (scope_get(w) == "true") ? a : b }
    return scope_get(w)   # positional/loop variable reference
}
# value in key:VALUE position: array (list) or scalar
function evalvalue(tkey, tidx, tfield,   c, listkey, cnt, w2) {
    c = peekc()
    if (c == "[") {
        listkey = (tfield == "") ? tkey : tkey "." tidx "." tfield
        adv(); cnt = 0
        while (1) {
            cnt++
            c = peekc()
            if (c == "{") emitrecord(listkey, cnt)
            else if (c == "'" || c ~ /[0-9]/) printf "I\t%s\t%d\t\t%s\n", listkey, cnt, evalscalar()
            else {
                w2 = ident()
                if (w2 == "true" || w2 == "false") printf "I\t%s\t%d\t\t%s\n", listkey, cnt, w2
                else if (peekc() != "(") fail("bad list item near: " substr(src, pos, 40))
                else callhelper(w2, listkey, cnt)
            }
            if (accept(",")) continue
            expect("]"); break
        }
        printf "A\t%s\t%d\n", listkey, cnt
        if (tfield != "") printf "I\t%s\t%d\t%s\t@L:%s\n", tkey, tidx, tfield, listkey
        return
    }
    if (tfield == "") fail("top-level value must be a list: " tkey)
    printf "I\t%s\t%d\t%s\t%s\n", tkey, tidx, tfield, evalscalar()
}
# record fields: shorthand (positional param) or key: scalar/nested-array
function emitrecord(key, idx,   w) {
    expect("{")
    while (1) {
        w = ident()
        if (w == "") fail("expected key near: " substr(src, pos, 60))
        if (peekc() == ":") { adv(); evalvalue(key, idx, w) }
        else printf "I\t%s\t%d\t%s\t%s\n", key, idx, w, scope_get(w)
        if (accept(",")) continue
        expect("}"); break
    }
}
# helper invocation: bind params positionally, emit the body record (+opts)
function callhelper(fname, key, idx,    params, np, argval, i, saved, ssrc, spos, sn, optstext, defbody) {
    if (!(fname in helperargs)) fail("unknown helper call: " fname)
    expect("(")
    np = split(helperargs[fname], params, "\036")
    for (i = 1; i <= np; i++) argval[i] = ""
    optstext = ""
    for (i = 1; i <= np; i++) {
        if (peekc() == ")") break
        if (peekc() == "{") { optstext = "{" capture_braces() "}"; argval[i] = "" }
        else argval[i] = evalscalar()
        if (!accept(",")) break
    }
    expect(")")
    saved = scope_save(); ssrc = src; spos = pos; sn = n
    nscope = 0
    for (i = 1; i <= np; i++) scope_set(params[i], argval[i])
    defbody = helperbody[fname]
    init(defbody); emitrecord(key, idx)
    if (optstext != "") { init(optstext); emitrecord(key, idx) }
    src = ssrc; pos = spos; n = sn
    scope_restore(saved)
}
# statement completeness: all brackets balanced and the text ends with ";"
function complete_stmt(t,   i, c, depth, instr, last) {
    depth = 0; instr = 0
    for (i = 1; i <= length(t); i++) {
        c = substr(t, i, 1)
        if (instr) { if (c == "\\") i++; else if (c == "'") instr = 0; continue }
        if (c == "'") instr = 1
        else if (c == "(" || c == "{" || c == "[") depth++
        else if (c == ")" || c == "}" || c == "]") depth--
    }
    if (depth != 0 || instr) return 0
    last = t; gsub(/[ \t\n]+$/, "", last)
    return substr(last, length(last), 1) == ";"
}
# index of the ")" matching the "(" at position 1 (quote-aware)
function matchparen(t,   i, c, depth, instr) {
    depth = 0; instr = 0
    for (i = 1; i <= length(t); i++) {
        c = substr(t, i, 1)
        if (instr) { if (c == "\\") i++; else if (c == "'") instr = 0; continue }
        if (c == "'") instr = 1
        else if (c == "(") depth++
        else if (c == ")") { depth--; if (depth == 0) return i }
    }
    return 0
}
# const externs and helper declarations
function do_const(stmt,   name, eq, rest, body, pclose, argstr, k, i) {
    gsub(/\n/, " ", stmt)
    sub(/^ *const +/, "", stmt)
    eq = index(stmt, "=")
    if (!eq) fail("const without =: " stmt)
    name = substr(stmt, 1, eq - 1); gsub(/[ \t]+$/, "", name)
    rest = substr(stmt, eq + 1); gsub(/^[ \t]+/, "", rest)
    sub(/;[ \t]*$/, "", rest)
    if (substr(rest, 1, 1) == "(") {
        pclose = matchparen(rest)
        if (!pclose) fail("unbalanced helper params: " name)
        argstr = substr(rest, 2, pclose - 2)
        gsub(/[ \t]/, "", argstr); gsub(/,/, "\036", argstr)
        helperargs[name] = argstr
        body = substr(rest, pclose + 1)
        sub(/^[ \t]*=>[ \t]*/, "", body)
        gsub(/[ \t]+$/, "", body)
        if (substr(body, 1, 1) == "(") body = substr(body, 2, length(body) - 2)
        gsub(/[ \t]+$/, "", body)
        if (substr(body, 1, 1) == "{") helperbody[name] = body
        else if (body ~ /^Object\.assign\(/) {
            i = index(body, "{")
            init(substr(body, i)); helperbody[name] = "{" capture_braces() "}"
        }
        else fail("unsupported helper body: " name)
        return
    }
    if (substr(rest, 1, 1) == "{") {
        init(rest); expect("{")
        while (1) {
            k = ident(); expect(":")
            if (peekc() == "[") {
                adv()
                i = -1   # JS arrays are 0-based: S.kind[0] is the first element
                while (peekc() != "]") { i++; extarr[name "\036" k "\036" i] = evalscalar(); if (!accept(",")) break }
                expect("]")
            } else ext[name "." k] = evalscalar()
            if (!accept(",")) break
        }
        expect("}")
        return
    }
    fail("unsupported const form: " name)
}
function finish_return(text,   w) {
    gsub(/^[ \t\n]+|[ \t\n]+$/, "", text)
    init(text)
    while (1) {
        w = ident(); expect(":")
        evalvalue(w, 0, "")
        if (!accept(",")) break
    }
    if (peekc() != "") fail("trailing data after return object: " substr(src, pos, 40))
}
{
    line = $0
    if (!started) { if (line ~ /renderVals\(\)/) started = 1; next }
    if (line ~ /<\/script>/) exit
    if (pend != "") { line = pend "\n" line; pend = "" }
    if (line ~ /^ *const /) {
        if (!complete_stmt(line)) { pend = line; next }
        do_const(line)
        next
    }
    if (line ~ /^ *return *\{/) {
        retbuf = line; sub(/^ *return *\{/, "", retbuf)
        inret = 1
        next
    }
    if (inret) {
        if (line ~ /^ *\};[ \t]*$/) {
            s = line; sub(/^ *\};[ \t]*$/, "", s)
            retbuf = retbuf "\n" s
            finish_return(retbuf)
            inret = 0; started = 2
            next
        }
        retbuf = retbuf "\n" line
        next
    }
}
AWKPASS1

# ---------------------------------------------------------------- pass 2 awk --
# Walks the template with a frame stack: repeat frames (sc-for) and conditional
# frames (sc-if), substituting {{path}} bindings per repetition and injecting
# data-conf roles from the per-screen table. Substitution is deferred to emit
# time so loop-variable bindings resolve per item.
cat > "$TMP_DIR/pass2.awk" <<'AWKPASS2'
function fail(m) { printf "pass2: %s\n", m > "/dev/stderr"; exit 1 }
function enc(s) {
    gsub(/&/, "\\&amp;", s); gsub(/</, "\\&lt;", s); gsub(/>/, "\\&gt;", s); gsub(/"/, "\\&quot;", s)
    return s
}
# split a binding path into its scope variable (pseg) and its field (pfield);
# a bare key leaves pfield empty
function splitpath(path) {
    pseg = path; pfield = ""
    if (path ~ /\./) { sub(/\..*/, "", pseg); pfield = path; sub(/^[^.]*\./, "", pfield) }
}
# lookup a binding path against the active scopes (innermost first)
function lookup(path,   k, i) {
    if (path == "true" || path == "false") return path
    splitpath(path)
    for (i = sd; i >= 1; i--) {
        if (svar[i] == pseg) {
            k = slist[i] "\036" sidx[i]
            if ((k "\036" pfield) in itemval) return itemval[k "\036" pfield]
            fail("no field " pfield " on " pseg " (item " sidx[i] " of " slist[i] ")")
        }
    }
    fail("unresolved binding {{" path "}}")
}
# resolve the list of a sc-for list attribute: top key or var.field
function resolvelist(path,   val, i, k) {
    if (path !~ /\./) {
        if (!(path in listcount)) fail("unknown list {{" path "}}")
        return path
    }
    splitpath(path)
    for (i = sd; i >= 1; i--) {
        if (svar[i] == pseg) {
            k = slist[i] "\036" sidx[i]
            if (!((k "\036" pfield) in itemval)) fail("{{" path "}} has no list")
            val = itemval[k "\036" pfield]
            if (val !~ /^@L:/) fail("{{" path "}} is not a list")
            return substr(val, 4)
        }
    }
    fail("list path {{" path "}} does not start with an active scope variable")
}
function substitute(line,   out, start, end, inner) {
    out = ""; start = index(line, "{{")
    while (start > 0) {
        out = out substr(line, 1, start - 1)
        line = substr(line, start + 2)
        end = index(line, "}}")
        if (!end) fail("unterminated binding")
        inner = substr(line, 1, end - 1)
        gsub(/^[ \t]+/, "", inner); gsub(/[ \t]+$/, "", inner)
        out = out enc(lookup(inner))
        line = substr(line, end + 2)
        start = index(line, "{{")
    }
    return out line
}
# role injection: the tag open that contains the pattern carries data-conf.
# A line may satisfy patterns of only one role; the injection anchor is the
# nearest preceding tag open, so mid-line patterns stamp the right element.
function applyroles(line,   i, p, firstp, hitname, anchor, after) {
    firstp = 0; hitname = ""
    for (i = 1; i <= nroles; i++) {
        p = index(line, rpat[i])
        if (!p) continue
        rolehits[i]++
        if (hitname == "") { hitname = rrole[i]; firstp = p }
        else if (hitname != rrole[i]) fail("line matches roles " hitname " and " rrole[i] ": " line)
        else if (p < firstp) firstp = p
    }
    if (hitname == "") return line
    if (index(line, "data-conf=\"" hitname "\"") > 0) return line
    anchor = 0
    for (j = firstp; j >= 1; j--) if (substr(line, j, 1) == "<") { anchor = j; break }
    if (!anchor || substr(line, anchor + 1, 1) !~ /^[A-Za-z]/) fail("role " hitname " has no tag anchor: " line)
    after = anchor + 1
    while (substr(line, after + 1, 1) ~ /^[A-Za-z0-9]/) after++
    return substr(line, 1, after) " data-conf=\"" hitname "\"" substr(line, after + 1)
}
# emit buffered entries: literals substitute+stamp, frame markers recurse
function emitbuf(bufstr,   ne, ent, i, o) {
    ne = split(bufstr, ent, "\036")
    for (i = 1; i < ne; i++) {
        o = ent[i]
        if (substr(o, 1, 3) == "@R:") emitrepeat(substr(o, 4) + 0)
        else if (substr(o, 1, 3) == "@I:") emitcond(substr(o, 4) + 0)
        else print applyroles(substitute(o))
    }
}
function emitrepeat(fi,   varname, lk, cnt, r) {
    varname = fvar[fi]
    lk = resolvelist(flist[fi])
    cnt = listcount[lk] + 0
    for (r = 1; r <= cnt; r++) {
        sd++; svar[sd] = varname; slist[sd] = lk; sidx[sd] = r
        emitbuf(frbuf[fi])
        sd--
    }
}
function emitcond(fi,   v) {
    v = lookup(fval[fi])
    if (v == "true") emitbuf(frbuf[fi])
}
function pushb(text) {
    if (d == 0) rootbuf = rootbuf text "\036"
    else cbuf[d] = cbuf[d] text "\036"
}
# push a fragment only when it carries more than whitespace
function pushws(text,   s) {
    s = text; gsub(/[ \t]/, "", s)
    if (s != "") pushb(text)
}
BEGIN {
    bpath = ENVIRON["BINDINGSFILE"]
    while ((getline bline < bpath) > 0) {
        split(bline, bf, "\t")
        if (bf[1] == "A") listcount[bf[2]] = bf[3] + 0
        else if (bf[1] == "I") itemval[bf[2] "\036" bf[3] "\036" bf[4]] = bf[5]
        else fail("bad protocol line: " bline)
    }
    close(bpath)
    nrules = split(ENVIRON["ROLES"], rl, "\n")
    for (i = 1; i <= nrules; i++) {
        if (rl[i] == "") continue
        p = index(rl[i], "|")
        if (!p) continue
        nroles++; rrole[nroles] = substr(rl[i], 1, p - 1); rpat[nroles] = substr(rl[i], p + 1)
    }
    d = 0; sd = 0; rootbuf = ""
}
{
    line = $0
    gsub(/[ \t]+$/, "", line)
    if (line == "") next
    while (1) {
        fpos = index(line, "<sc-for ")
        ipos = index(line, "<sc-if ")
        cpos = index(line, "</sc-for>")
        xpos = index(line, "</sc-if>")
        best = 0; kind = ""
        if (fpos) { best = fpos; kind = "for" }
        if (ipos && (!best || ipos < best)) { best = ipos; kind = "if" }
        if (cpos && (!best || cpos < best)) { best = cpos; kind = "endfor" }
        if (xpos && (!best || xpos < best)) { best = xpos; kind = "endif" }
        if (!best) break
        head = substr(line, 1, best - 1)
        line = substr(line, best)
        if (kind == "for" || kind == "if") {
            gt = index(line, ">")
            if (!gt) fail("unterminated " kind " tag")
            tag = substr(line, 1, gt); line = substr(line, gt + 1)
            pushws(head)
            if (kind == "for") {
                if (!match(tag, /list="{{[^}]*}}"/)) fail("sc-for without list: " tag)
                listv = substr(tag, RSTART + 8, RLENGTH - 11)
                if (!match(tag, /as="[^"]*"/)) fail("sc-for without as: " tag)
                asv = substr(tag, RSTART + 4, RLENGTH - 5)
                d++; ckind[d] = "for"; cvar[d] = asv; clist[d] = listv; cbuf[d] = ""
            } else {
                if (!match(tag, /value="{{[^}]*}}"/)) fail("sc-if without value: " tag)
                valp = substr(tag, RSTART + 9, RLENGTH - 12)
                gsub(/^[ \t]+/, "", valp); gsub(/[ \t]+$/, "", valp)
                d++; ckind[d] = "if"; cval[d] = valp; cbuf[d] = ""
            }
            continue
        }
        # close tag: the fragment before it (already split off as `head`)
        # belongs inside the frame; the frame is retired under a unique id
        # so sibling frames never collide
        ct = (kind == "endfor") ? "</sc-for>" : "</sc-if>"
        pushws(head)
        if (d == 0) fail("unexpected close tag " ct)
        fseq++
        fvar[fseq] = cvar[d]; flist[fseq] = clist[d]; fval[fseq] = cval[d]
        frbuf[fseq] = cbuf[d]
        marker = (kind == "endfor") ? ("@R:" fseq) : ("@I:" fseq)
        if (d == 1) rootbuf = rootbuf marker "\036"
        else cbuf[d - 1] = cbuf[d - 1] marker "\036"
        d--
        line = substr(line, length(ct) + 1)
    }
    if (line != "") pushb(line)
}
END {
    if (d != 0) fail("unclosed sc-for/sc-if at end of template")
    emitbuf(rootbuf)
    for (i = 1; i <= nroles; i++)
        if (rolehits[i] == 0) fail("role pattern never matched: " rrole[i] " | " rpat[i])
}
AWKPASS2

# ------------------------------------------------------------------ flatten --
# flatten_one SOURCE OUT SCREEN — build one static page from one board.
flatten_one() {
    _src=$1
    _out=$2
    _screen=$3
    eval "_roles=\$ROLES_$_screen"

    # pre-data part: everything before the board's data script
    sed '/data-dc-script/,$d' "$_src" > "$TMP_DIR/pre.html"
    # helmet styles (head injection) with the remote font links stripped
    sed -n '/^<helmet>$/,/^<\/helmet>$/p' "$TMP_DIR/pre.html" | sed '1d;$d' > "$TMP_DIR/helmet.html"
    grep -v 'fonts.googleapis' "$TMP_DIR/helmet.html" > "$TMP_DIR/head.html" || true
    [ -s "$TMP_DIR/head.html" ] || die "empty helmet style block in $_src"
    # body template: the x-dc body only (after <x-dc>, minus the helmet block,
    # minus the closing wrapper line)
    awk '/^<x-dc>$/{seen=1; next} seen' "$TMP_DIR/pre.html" \
        | sed '/^<helmet>$/,/^<\/helmet>$/d' | sed '/^<\/x-dc>$/d' > "$TMP_DIR/template.html"
    # data part: the renderVals body
    sed -n '/data-dc-script/,/<\/script>/p' "$_src" | sed '1d;$d' > "$TMP_DIR/data.js"
    [ -s "$TMP_DIR/data.js" ] || die "no renderVals data found in $_src"

    awk -f "$TMP_DIR/pass1.awk" "$TMP_DIR/data.js" > "$TMP_DIR/bindings.tsv"
    [ -s "$TMP_DIR/bindings.tsv" ] || die "empty bindings for $_screen"

    ROLES=$_roles BINDINGSFILE="$TMP_DIR/bindings.tsv" \
        awk -f "$TMP_DIR/pass2.awk" "$TMP_DIR/template.html" > "$TMP_DIR/body.html"
    [ -s "$TMP_DIR/body.html" ] || die "empty body for $_screen"

    _title=$(sed -n 's/^<title>\(.*\)<\/title>$/\1/p' "$_src" | head -n 1)
    [ -n "$_title" ] || die "no title found in $_src"

    {
        printf '<!doctype html>\n<html lang="en">\n<head>\n<meta charset="utf-8">\n'
        printf '<title>%s</title>\n' "$_title"
        printf '<style>\n'
        font_block "$_src"
        printf '</style>\n'
        cat "$TMP_DIR/head.html"
        printf '</head>\n<body>\n'
        cat "$TMP_DIR/body.html"
        printf '</body>\n</html>\n'
    } > "$_out"

    # M6 guards: nothing unresolved, nothing remote
    if grep -q '{{' "$_out"; then die "unresolved binding survived in $_out"; fi
    if grep -qiE 'https?://' "$_out"; then die "remote URL survived in $_out"; fi
}

for s in $SCREENS; do
    flatten_one "$CANVAS_DIR/$s.dc.html" "$PAGES_DIR/$s.html" "$s"
done

if [ "$CHECK" -eq 1 ]; then
    _rc=0
    for s in $SCREENS; do
        if ! cmp -s "$PAGES_DIR/$s.html" "$SCRIPT_DIR/$s.html"; then
            printf 'DIFF %s.html (regeneration differs from the committed page)\n' "$s"
            diff "$SCRIPT_DIR/$s.html" "$PAGES_DIR/$s.html" | head -n 10 || true
            _rc=1
        fi
    done
    if [ "$_rc" -eq 0 ]; then printf 'OK: 10 pages byte-identical\n'; fi
    exit "$_rc"
fi

mkdir -p "$OUT_DIR"
for s in $SCREENS; do
    cp "$PAGES_DIR/$s.html" "$OUT_DIR/$s.html"
done
printf 'wrote 10 pages to %s\n' "$OUT_DIR"
