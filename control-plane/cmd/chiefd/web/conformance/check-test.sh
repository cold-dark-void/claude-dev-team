#!/usr/bin/env bash
# CDT-714 T6 — the checker lane: proves the contract check.sh ships (SPEC-048).
#
# Sections:
#   AC4 — the committed Dockerfile and check.sh's docker invocation carry the
#     maintainer pin strings verbatim: the base digest, the chromium version
#     gate, and the run flags. No remote URL, no Playwright, no Node.
#   AC8 — the fixture carries its recorded provenance and no invented-rows
#     marker; the lane loads nothing from outside loopback; every bundled
#     woff2 has its OFL file beside it.
#   AC6 — the committed reference is regenerable: `generate.sh --check`
#     rebuilds the 10 pages into a temp dir and reports them byte-identical.
#   AC7 — a stubbed `docker` on PATH: Layer A still prints, the run exits 1
#     naming chief-conformance:cdt-714 (fail closed, the stream/test.sh
#     contract). The capture doubles as the Layer A row source for the
#     cross-check below.
#   Layer A cross-check — the T5 Go test runs in the G-02 image (digest-
#     pinned, maintainer-approved) and its per-screen row table must equal
#     the table check.sh's awk Layer A prints.
#   AC1 — row format and exit codes on a staged all-PASS tree (exit 0) and on
#     a staged tree whose sides disagree (exit 1). The measurement path is a
#     stubbed `docker` emitting canned rows, so no container runs and the
#     branch is proven hermetically. A third staged run faults the harness
#     channel: the fault rows count toward the exit code even when Layer A
#     is all-PASS (M1 — a fault is never a skip).
#   AC5 — the M3 comparison semantics over the same jq program check.sh
#     runs: colour and font exact; size, padding, gap, radius, width within
#     ±2 px; a role on one side and missing on the other is a FAIL row. The
#     C7 roster classes ride here too: the roster verdict, the live-only
#     class, and the over-ceiling row, driven through check.sh's own program.
#   AC2 spot — the real check.sh run on this branch exits 0. CDT-715-C7's
#     drift flip turns the ratified designed drift (the per-screen roster keys
#     and the shared-DOM live-only class) into the ROSTER verdict, so every
#     FAIL row is a regression and the checker is an exit-code gate (C6 QA
#     P3(3)). The section pins the run exactly: zero non-roster FAIL rows, the
#     per-screen ROSTER count, and the per-role ROSTER bucket for the rostered
#     roles (C6 QA P3(1), C8 P3(c)).
#
# Usage: bash control-plane/cmd/chiefd/web/conformance/check-test.sh [--layer-a]
#   --layer-a runs only the AC7 capture and the Layer A cross-check.
# Exit: 0 every section passed; 1 any section failed, or the pinned image is
# absent (fail closed — the stream/test.sh contract).
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../../../../../" && pwd)
CHECK="$HERE/check.sh"
IMAGE=chief-conformance:cdt-714
GOIMAGE=golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea
SCREENS="Main Console Kanban Timeline ChatFirst RunDetail Palette Mobile Calm Triage"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/cdt714-check-test.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

LAYERA_ONLY=0
case "${1:-}" in
  --layer-a) LAYERA_ONLY=1 ;;
  "") ;;
  *) echo "usage: check-test.sh [--layer-a]" >&2; exit 2 ;;
esac

FAILED=0
ok() {
  echo "ok   ($1) $2"
}
bad() {
  echo "FAIL ($1): $2" >&2
  FAILED=1
}

# ------------------------------------------------------------------- AC4 --
if [ "$LAYERA_ONLY" -eq 0 ]; then
echo "== AC4 — the pinned container strings are verbatim (M4)"
have() { # ac fixed-string file label
  if grep -qF -- "$2" "$3"; then
    ok "$1" "$4"
  else
    bad "$1" "$4"
  fi
}
have AC4 'FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0' \
  "$HERE/Dockerfile" "Dockerfile base digest verbatim"
have AC4 'dpkg --compare-versions "$v" ge "156.0.8078.114"' \
  "$HERE/Dockerfile" "chromium >= 156.0.8078.114 gate verbatim"
have AC4 'docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp' \
  "$CHECK" "run flags: rm, network, user, read-only, tmpfs"
have AC4 '-e HOME=/tmp -v "$dir:/work:ro"' "$CHECK" "run flags: HOME and the read-only work mount"
have AC4 'chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage' \
  "$CHECK" "chromium flags verbatim"
have AC4 '--user-data-dir=/tmp/p' "$CHECK" "run flag: user-data-dir under the tmpfs"
have AC4 '--dump-dom' "$CHECK" "measurement via --dump-dom"
have AC4 "$IMAGE" "$CHECK" "Layer B names the pinned image"
# The invocation path only: measure.js is a browser driver whose DOM code
# legitimately names nodes; the Dockerfile must install no Node runtime.
if grep -qiE 'playwright|(^|[^a-z])node([^a-z]|$)|npm' "$CHECK" "$HERE/Dockerfile" "$HERE/stage.sh"; then
  bad AC4 "a Playwright, Node, or npm token in the invocation path"
else
  ok AC4 "no Playwright, Node, or npm in the invocation path"
fi

fi

# ------------------------------------------------------------------- AC8 --
if [ "$LAYERA_ONLY" -eq 0 ]; then
echo "== AC8 — recorded fixture, loopback-only, OFL fonts (M10)"
if jq -e '.provenance.journal and .provenance.snapshot_boundary and .provenance.recorded_at' \
    "$HERE/fixture.json" >/dev/null; then
  ok AC8 "the fixture carries its provenance: journal, snapshot boundary, record time"
else
  bad AC8 "the fixture's provenance block is missing or incomplete"
fi
if grep -qi 'invented' "$HERE/fixture.json"; then
  bad AC8 "the fixture carries an invented-rows marker"
else
  ok AC8 "no invented-rows marker in the fixture (recorded journal data only)"
fi
# The OFL license files quote the projects' homepages in their text; they are
# never loaded by the checker or the pages, so they stay out of this scan.
if grep -rnoE 'https?://[^" )]+' --include='*.sh' --include='*.js' --include='*.json' --include='*.html' --include='*.css' --include='*.md' --include='*.awk' \
    "$HERE" "$ROOT/docs/mockups/chief-ui-canvas/reference" \
    | grep -vE '127\.0\.0\.1|localhost' >/dev/null; then
  bad AC8 "a non-loopback URL in the lane or the reference pages"
else
  ok AC8 "loopback-only: no non-loopback URL in the lane or the reference pages"
fi
FONTS="$ROOT/docs/mockups/chief-ui-canvas/reference/fonts"
WEBFONTS="$ROOT/control-plane/cmd/chiefd/web/fonts"
shopt -s nullglob
OFL_FAIL=0
WOFF2_N=0
for dir in "$FONTS" "$WEBFONTS"; do
for f in "$dir"/*.woff2; do
  WOFF2_N=$((WOFF2_N + 1))
  if [ ! -f "${f%.woff2}.OFL.txt" ]; then
    bad AC8 "no OFL license beside $(basename "$f")"
    OFL_FAIL=1
  fi
done
done
shopt -u nullglob
if [ "$WOFF2_N" -eq 0 ]; then
  bad AC8 "no woff2 found under reference/fonts"
elif [ "$OFL_FAIL" -eq 0 ]; then
  ok AC8 "every bundled woff2 ($WOFF2_N) has its OFL file beside it"
fi
fi

# ------------------------------------------------------------------- AC6 --
if [ "$LAYERA_ONLY" -eq 0 ]; then
echo "== AC6 — the committed reference regenerates byte-identical (M6)"
AC6_RC=0
bash "$ROOT/docs/mockups/chief-ui-canvas/reference/generate.sh" --check \
  >"$WORK/ac6.out" 2>&1 || AC6_RC=$?
if [ "$AC6_RC" -eq 0 ]; then
  ok AC6 "generate.sh --check exits 0"
else
  bad AC6 "generate.sh --check exits $AC6_RC, expected 0: $(tail -3 "$WORK/ac6.out")"
fi
if grep -qxF 'OK: 10 pages byte-identical' "$WORK/ac6.out"; then
  ok AC6 "the report names the 10 committed pages byte-identical"
else
  bad AC6 "no 'OK: 10 pages byte-identical' report: $(tail -3 "$WORK/ac6.out")"
fi
fi

# -------------------------------------------------- AC7 + the Layer A capture --
# Runs in every mode: its stdout is the Layer A row source for the cross-check.
# The stub answers `docker image inspect` with failure, so check.sh prints
# Layer A and then fails closed — its stdout is Layer A's rows only, which is
# exactly what the cross-check needs.
capture_layer_a() {
  mkdir -p "$WORK/stubbin"
  cat >"$WORK/stubbin/docker" <<'STUB'
#!/usr/bin/env bash
# CDT-714 T6 stub: image inspect fails, so check.sh fails closed after Layer A.
if [ "${1:-}" = image ] && [ "${2:-}" = inspect ]; then
  exit 1
fi
echo "stub docker: unexpected call: $*" >&2
exit 1
STUB
  chmod +x "$WORK/stubbin/docker"
  PATH="$WORK/stubbin:$PATH" bash "$CHECK" >"$WORK/layerA.out" 2>"$WORK/layerA.err"
}

echo "== AC7 — image absent fails closed after Layer A (M5)"
AC7_RC=0
capture_layer_a || AC7_RC=$?
if [ "$AC7_RC" -ne 1 ]; then
  bad AC7 "expected exit 1, got $AC7_RC"
else
  ok AC7 "the run exits 1"
fi
if grep -qF 'FAIL: chief-conformance:cdt-714 image is absent — the conformance lane cannot run (AC7)' \
    "$WORK/layerA.err"; then
  ok AC7 "the message names chief-conformance:cdt-714"
else
  bad AC7 "the image-absent message is missing from stderr"
fi
if grep -q '^screen ' "$WORK/layerA.out" && grep -qE ' (PASS|FAIL)$' "$WORK/layerA.out"; then
  ok AC7 "Layer A rows still print before the fail-closed exit"
else
  bad AC7 "Layer A rows did not print"
fi

# ------------------------------------------------ Layer A cross-check --
echo "== Layer A cross-check — the T5 Go test vs check.sh's awk rows"
if ! docker image inspect "$GOIMAGE" >/dev/null 2>&1; then
  echo "FAIL: the G-02 image $GOIMAGE is absent — the cross-check cannot run" >&2
  exit 1
fi
if docker run --rm -v "$ROOT:/src:ro" -w /src/control-plane \
    -e GOCACHE=/tmp/gocache -e GOMODCACHE=/tmp/gomodcache -e GOFLAGS=-buildvcs=false \
    "$GOIMAGE" go test ./cmd/chiefd/ -run LayerA -count=1 -v \
    >"$WORK/go-test.log" 2>&1; then
  ok LAYERA "the T5 Go test passes in the G-02 image"
else
  bad LAYERA "the T5 Go test failed"
fi
grep -oE '[A-Za-z]+: [0-9]+ rows, [0-9]+ PASS, [0-9]+ FAIL' "$WORK/go-test.log" \
  | sed -E 's/^([A-Za-z]+): /\1 /' | sort >"$WORK/go.table"
awk '($NF == "PASS" || $NF == "FAIL") && NF >= 5 { c[$1]++; if ($NF == "PASS") p[$1]++; else f[$1]++ }
     END { for (s in c) printf "%s %d rows, %d PASS, %d FAIL\n", s, c[s], p[s], f[s] }' \
  "$WORK/layerA.out" | sort >"$WORK/awk.table"
if [ "$(wc -l <"$WORK/go.table")" -eq 10 ]; then
  ok LAYERA "the Go table covers all 10 screens"
else
  bad LAYERA "the Go table covers $(wc -l <"$WORK/go.table") screens, expected 10"
fi
if diff -u "$WORK/go.table" "$WORK/awk.table" >"$WORK/go-diff.txt"; then
  ok LAYERA "the Go rows and check.sh's awk rows agree per screen"
else
  bad LAYERA "the two Layer A tables disagree"
  sed 's/^/  /' "$WORK/go-diff.txt" >&2
fi
if [ "$LAYERA_ONLY" -eq 1 ]; then
  if [ "$FAILED" -eq 0 ]; then
    echo "check-test (--layer-a): PASS"
    exit 0
  fi
  echo "check-test (--layer-a): FAIL — a section above failed"
  exit 1
fi

# ------------------------------------------------------- AC1 staged runs --
# A staged repo tree: synthetic reference pages + a synthetic live scope whose
# every Layer A row passes, and a stub `docker` whose canned measurement rows
# agree between the sides (pass mode) or disagree (fail mode). No container
# runs; the branch under proof is the checker's own output and exit code.
STAGE="$WORK/ac1root"
build_stage_tree() {
  D="$1"
  mkdir -p "$D/control-plane/cmd/chiefd/web/conformance/stream" \
           "$D/control-plane/cmd/chiefd/web/fonts" \
           "$D/docs/mockups/chief-ui-canvas/reference/fonts" \
           "$D/docs/internal/control-plane"
  cp "$CHECK" "$HERE/stage.sh" "$HERE/measure.js" "$HERE/fixture.json" \
     "$HERE/fixture-view.js" "$HERE/probe.html" "$HERE/layerA.awk" \
     "$D/control-plane/cmd/chiefd/web/conformance/"
  cp "$HERE/stream/stub.js" "$D/control-plane/cmd/chiefd/web/conformance/stream/"
  cp "$ROOT/docs/internal/control-plane/lifecycle-graph.json" "$D/docs/internal/control-plane/"
  cp "$ROOT"/docs/mockups/chief-ui-canvas/reference/fonts/*.woff2 \
     "$D/control-plane/cmd/chiefd/web/fonts/"
  cp "$ROOT"/docs/mockups/chief-ui-canvas/reference/fonts/*.woff2 \
     "$D/docs/mockups/chief-ui-canvas/reference/fonts/"

  cat >"$D/control-plane/cmd/chiefd/web/style.css" <<'CSS'
:root {
  --bg: #445566;
  --text: #112233;
  --accent: #ff8800;
  --sans: "Inter", sans-serif;
}
CSS
  cat >"$D/control-plane/cmd/chiefd/web/index.html" <<'HTML'
<!doctype html>
<html>
<head><link rel="stylesheet" href="style.css"></head>
<body data-view="board">
<div data-conf="view-root"></div>
<div data-conf="cell"></div>
<script src="app.js"></script>
</body>
</html>
HTML
  printf 'document.title = "cdt714-ac1";\n' >"$D/control-plane/cmd/chiefd/web/app.js"

  PAGE='<html><head><style>
body{background:#445566;color:#112233;font-family:Inter,sans-serif}
a{color:#ff8800}
</style></head><body data-conf="view-root" style="color:#112233;font-family:Inter,sans-serif">
<div data-conf="cell">cell</div>
</body></html>'
  for S in $SCREENS; do
    printf '%s\n' "$PAGE" >"$D/docs/mockups/chief-ui-canvas/reference/$S.html"
  done
}
build_stage_tree "$STAGE"

mk_stub_docker() { # $1: pass | fail
  mkdir -p "$WORK/ac1bin"
  cat >"$WORK/ac1bin/docker" <<STUB
#!/usr/bin/env bash
# CDT-714 T6 stub docker: no container is pulled or run. The measurement JSON
# is canned so the AC1 branch runs are hermetic and deterministic. The two
# sides carry the same rows in pass mode; in fail mode the live side drifts
# past the M3 tolerances (font exact, 3 px size/gap/radius) while the 2 px
# padding edge still passes.
set -u
if [ "\${1:-}" = image ]; then
  exit 0
fi
if [ "\${1:-}" != run ]; then
  echo "stub docker: unexpected call: \$*" >&2
  exit 1
fi
src=""; prev=""
for a in "\$@"; do
  if [ "\$prev" = "-v" ]; then src="\$a"; fi
  prev="\$a"
done
case "\$src" in *ref-*) side=ref ;; *live-*) side=live ;; *) side=probe ;; esac
rows='{"rows":[{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}]}'
if [ "\${STUB_MODE:-pass}" = fail ] && [ "\$side" = live ]; then
  rows='{"rows":[{"role":"cell","i":0,"fontFamily":"JetBrains Mono, monospace","fontSize":"19px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 10px","gap":"11px","borderRadius":"9px","w":320}]}'
fi
fault=""
if [ "\${STUB_MODE:-pass}" = fault ] && [ "\$side" = live ]; then
  # the harness fault channel: a fault is a FAIL row, never a skip
  fault='<pre id="conformance-error">the live driver faulted: the fixture fetch failed</pre>'
fi
printf '<html><body><pre id="probe-ready">landed</pre><pre id="conf-rows">%s</pre>%s</body></html>\n' "\$rows" "\$fault"
STUB
  chmod +x "$WORK/ac1bin/docker"
}

echo "== AC1 — row format and exit codes (all-PASS branch)"
mk_stub_docker
AC1_RC=0
STUB_MODE=pass PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" \
  >"$WORK/ac1-pass.out" 2>"$WORK/ac1-pass.err" || AC1_RC=$?
if [ "$AC1_RC" -eq 0 ]; then
  ok AC1 "the all-PASS staged run exits 0"
else
  bad AC1 "the all-PASS staged run exits $AC1_RC, expected 0"
fi
if [ "$(tail -1 "$WORK/ac1-pass.out")" = "conformance: PASS — 0 designed-drift row(s) rostered" ]; then
  ok AC1 "the run ends on the all-PASS verdict with its roster count"
else
  bad AC1 "the run does not end on the all-PASS verdict: $(tail -1 "$WORK/ac1-pass.out")"
fi
if [ "$(grep -c '^screen ' "$WORK/ac1-pass.out")" -eq 2 ]; then
  ok AC1 "one header row per layer"
else
  bad AC1 "expected 2 header rows, found $(grep -c '^screen ' "$WORK/ac1-pass.out")"
fi
if awk -v screens="$SCREENS" '
    /^(Layer A|Layer B) \(SPEC-048/ { next }
    /^screen +token +expected +actual +result$/ { next }
    /^conformance: (PASS|FAIL)/ { next }
    {
      good = 0
      n = split(screens, S, " ")
      for (i = 1; i <= n; i++) if ($1 == S[i]) good = 1
      if (!good) { print "row does not start with a screen name: " $0; badline = 1; exit 1 }
      if (NF < 5) { print "row is short of five fields: " $0; badline = 1; exit 1 }
      if ($NF != "PASS" && $NF != "FAIL" && $NF != "ROSTER") { print "row verdict is not PASS/FAIL/ROSTER: " $0; badline = 1; exit 1 }
      seen[$1] = 1
    }
    END {
      if (badline) exit 1
      m = 0
      for (k in seen) m++
      if (m != 10) { print m " screens in the output, expected 10"; exit 1 }
    }' \
    "$WORK/ac1-pass.out" >"$WORK/ac1-fmt.err"; then
  ok AC1 "every row is screen | role/token | expected | actual | PASS/FAIL/ROSTER, all 10 screens"
else
  bad AC1 "row format: $(cat "$WORK/ac1-fmt.err")"
fi
if grep -qE ' FAIL$' "$WORK/ac1-pass.out"; then
  bad AC1 "the all-PASS run carries a FAIL row"
else
  ok AC1 "no FAIL row in the all-PASS run"
fi
if grep -qE '^Calm +cell\[0\]:fontSize +16px +16px +PASS$' "$WORK/ac1-pass.out"; then
  ok AC1 "a measured property row carries the expected shape (role[i]:PROPERTY)"
else
  bad AC1 "the expected Calm cell[0]:fontSize row shape is missing"
fi

echo "== AC1 — row format and exit codes (any-FAIL branch)"
AC1F_RC=0
STUB_MODE=fail PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" \
  >"$WORK/ac1-fail.out" 2>"$WORK/ac1-fail.err" || AC1F_RC=$?
if [ "$AC1F_RC" -eq 1 ]; then
  ok AC1 "the disagreeing staged run exits 1"
else
  bad AC1 "the disagreeing staged run exits $AC1F_RC, expected 1"
fi
if grep -qE '^conformance: FAIL — [0-9]+ failing row' "$WORK/ac1-fail.out"; then
  ok AC1 "the run ends on the FAIL verdict with a count"
else
  bad AC1 "the run does not end on the FAIL verdict"
fi
if grep -qE '^Calm +cell\[0\]:fontSize +.* +FAIL$' "$WORK/ac1-fail.out" \
    && grep -qE '^Calm +cell\[0\]:fontFamily +.* +FAIL$' "$WORK/ac1-fail.out"; then
  ok AC1 "the drifted properties carry FAIL rows"
else
  bad AC1 "the drifted properties do not carry FAIL rows"
fi
if grep -qE '^Calm +cell\[0\]:padding +.* +PASS$' "$WORK/ac1-fail.out"; then
  ok AC1 "the 2 px padding edge still PASSes inside the failing run"
else
  bad AC1 "the 2 px padding edge did not PASS inside the failing run"
fi

# The M1 fault-row case: Layer A all-PASS, then the harness faults on the
# live side of every screen. row() counts the fault rows itself, so the run
# exits 1 even though no measured row ever failed — a fault is never a skip.
echo "== AC1 — a Layer B fault is counted (a fault row ⇒ exit 1)"
AC1X_RC=0
STUB_MODE=fault PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" \
  >"$WORK/ac1-fault.out" 2>"$WORK/ac1-fault.err" || AC1X_RC=$?
if [ "$AC1X_RC" -eq 1 ]; then
  ok AC1 "the faulted staged run exits 1 with Layer A all-PASS"
else
  bad AC1 "the faulted staged run exits $AC1X_RC, expected 1"
fi
if grep -qE '^Calm +harness-fault +no fault \(live\) +.*FAIL$' "$WORK/ac1-fault.out"; then
  ok AC1 "the harness fault carries its FAIL row"
else
  bad AC1 "the harness-fault FAIL row is missing from the faulted run"
fi
if [ "$(grep -cE ' FAIL$' "$WORK/ac1-fault.out")" -eq 10 ]; then
  ok AC1 "exactly one FAIL row per screen: the fault row itself"
else
  bad AC1 "expected 10 fault FAIL rows, found $(grep -cE ' FAIL$' "$WORK/ac1-fault.out")"
fi
if grep -qE '^conformance: FAIL — 10 failing row\(s\)$' "$WORK/ac1-fault.out"; then
  ok AC1 "the FAIL verdict counts the fault rows"
else
  bad AC1 "the FAIL verdict does not count the fault rows"
fi

# ------------------------------------------------------------- AC5 --
# The same jq program check.sh runs, extracted from its heredoc, over
# synthetic side rows: M3's tolerance matrix.
awk '/cmp\.jq" <<.JQ.$/{f = 1; next} f && /^JQ$/{exit} f{print}' "$CHECK" >"$WORK/cmp.jq"
if [ ! -s "$WORK/cmp.jq" ] || ! grep -q 'def props' "$WORK/cmp.jq"; then
  bad AC5 "the comparison program could not be extracted from check.sh"
  echo "check-test: FAIL — a section above failed"
  exit 1
fi
CELL='{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}'
ITEM='{"role":"palette-item","i":1,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}'
ITEM_WIDE='{"role":"palette-item","i":1,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":330}'
case_run() { # ac label ref-row live-row token want-verdict assert-no-other-FAIL [screen]
  # The program takes the screen as a named value; an empty one keeps the
  # roster and the live-only class inert, which is what the M3 cases run.
  local screen="${7:-}"
  printf '{"rows":[%s]}' "$2" >"$WORK/c5r.json"
  printf '{"rows":[%s]}' "$3" >"$WORK/c5l.json"
  if ! jq -nrc -f "$WORK/cmp.jq" --slurpfile R "$WORK/c5r.json" --slurpfile L "$WORK/c5l.json" \
      --arg screen "$screen" >"$WORK/c5.tsv"; then
    bad AC5 "$1: the comparison program failed"
    return 0
  fi
  if awk -F'\t' -v tok="$4" -v want="$5" '
      $1 == tok { found = 1; got = $NF }
      END { exit !(found && got == want) }' "$WORK/c5.tsv"; then
    ok AC5 "$1"
  else
    bad AC5 "$1 (wanted $4 -> $5)"
  fi
  if [ "${6:-0}" -eq 1 ] \
      && awk -F'\t' '$NF == "FAIL" { f++; print } END { exit !(f > 0) }' "$WORK/c5.tsv" >"$WORK/c5extra"; then
    bad AC5 "$1 (unexpected FAIL rows): $(head -3 "$WORK/c5extra")"
  fi
}

echo "== AC5 — comparison semantics over check.sh's own jq program (M3)"
# colour and font exact
case_run "colour exact" "$CELL" "$CELL" "cell[0]:color" PASS 1
case_run "colour drift fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(19, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:color" FAIL 0
case_run "background colour exact" "$CELL" "$CELL" "cell[0]:backgroundColor" PASS 1
case_run "background colour drift fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(241, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:backgroundColor" FAIL 0
case_run "font case and spacing only passes" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"inter,  SANS-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontFamily" PASS 1
case_run "font family drift fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"JetBrains Mono, monospace","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontFamily" FAIL 0
case_run "font weight exact" "$CELL" "$CELL" "cell[0]:fontWeight" PASS 1
case_run "font weight drift fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"700","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontWeight" FAIL 0
# the ±2 px group: size, padding, gap, radius, width — 2 px passes, 3 px fails
case_run "font size +2 px passes" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"18px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontSize" PASS 1
case_run "font size +3 px fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"19px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontSize" FAIL 0
case_run "padding +2 px passes" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 10px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:padding" PASS 1
case_run "padding +3 px fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 11px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:padding" FAIL 0
case_run "gap +2 px passes" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"10px","borderRadius":"6px","w":320}' \
  "cell[0]:gap" PASS 1
case_run "gap +3 px fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"11px","borderRadius":"6px","w":320}' \
  "cell[0]:gap" FAIL 0
case_run "radius +2 px passes" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"8px","w":320}' \
  "cell[0]:borderRadius" PASS 1
case_run "radius +3 px fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"9px","w":320}' \
  "cell[0]:borderRadius" FAIL 0
case_run "width +2 px passes" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":322}' \
  "cell[0]:width" PASS 1
case_run "width +3 px fails" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":323}' \
  "cell[0]:width" FAIL 0
case_run "skeleton mismatch fails inside tolerance" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"1.6em","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontSize" FAIL 0
# M2: a role on one side and missing on the other is a FAIL row, not a skip
case_run "role missing from the live side fails" \
  '{"role":"extra","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "" "extra[0]:data-conf" FAIL 0
case_run "role missing from the reference side fails" "" "$CELL" "cell[0]:data-conf" FAIL 0

# CDT-715-C7 r1: the ROSTER class, over the same program. A roster key's drift
# reads ROSTER on its own screen and stays a FAIL on any other; a roster key
# that matches emits PASS (a cell retires by improvement).
case_run "a roster key rosters its own screen's drift" "$ITEM" "$ITEM_WIDE" \
  "palette-item[1]:width" ROSTER 0 Palette
case_run "the same drift on another screen stays a FAIL" "$ITEM" "$ITEM_WIDE" \
  "palette-item[1]:width" FAIL 0 Main
case_run "a roster key that matches emits PASS" "$ITEM" "$ITEM" \
  "palette-item[1]:width" PASS 1 Palette
# The live-only class: under its ceiling a live-only row reads ROSTER, and the
# class stays inert (every row a FAIL) when the caller names no screen.
case_run "a live-only row rosters under its ceiling" "" "$CELL" \
  "cell[0]:data-conf" ROSTER 0 Palette
case_run "an empty screen: the live-only row stays a FAIL" "" "$CELL" \
  "cell[0]:data-conf" FAIL 0

many_live() { # count — $count synthetic live rows as one measurement JSON
  local rows="" i
  for ((i = 0; i < $1; i++)); do
    if [ -n "$rows" ]; then
      rows+=","
    fi
    rows+="{\"role\":\"cell\",\"i\":$i,\"fontFamily\":\"Inter, sans-serif\",\"fontSize\":\"16px\",\"fontWeight\":\"600\",\"color\":\"rgb(18, 52, 86)\",\"backgroundColor\":\"rgb(240, 240, 240)\",\"padding\":\"4px 8px\",\"gap\":\"8px\",\"borderRadius\":\"6px\",\"w\":320}"
  done
  printf '{"rows":[%s]}' "$rows"
}

# Over the ratified ceiling is a new marker in the shared DOM: it emits the
# live-only-drift FAIL row, so a marker regression bites the exit code.
printf '{"rows":[]}' >"$WORK/c5r.json"
many_live 57 >"$WORK/c5l.json"
if jq -nrc -f "$WORK/cmp.jq" --slurpfile R "$WORK/c5r.json" --slurpfile L "$WORK/c5l.json" \
    --arg screen Main >"$WORK/c5.tsv" \
    && awk -F'\t' '$1 == "live-only-drift" && $NF == "FAIL" { found = 1 } END { exit !found }' \
        "$WORK/c5.tsv"; then
  ok AC5 "57 live-only rows on Main (ceiling 56) emit the live-only-drift FAIL row"
else
  bad AC5 "the over-ceiling run carries no live-only-drift FAIL row"
fi
many_live 56 >"$WORK/c5l.json"
if jq -nrc -f "$WORK/cmp.jq" --slurpfile R "$WORK/c5r.json" --slurpfile L "$WORK/c5l.json" \
    --arg screen Main >"$WORK/c5.tsv" \
    && awk -F'\t' -v want=56 '{ n++; if ($NF == "FAIL") f++; if ($NF == "ROSTER") r++ }
        END { exit !(n == want && r == want && !f) }' "$WORK/c5.tsv"; then
  ok AC5 "56 live-only rows on Main roster: the ceiling itself is not a fail"
else
  bad AC5 "the at-ceiling run is not all-ROSTER: $(cut -f4 "$WORK/c5.tsv" | sort | uniq -c | tr '\n' ' ')"
fi

# ------------------------------------------------------- AC2 spot assertion --
# CDT-715-C7's drift flip: the real run is green. Every designed-drift row is
# rostered, so a FAIL row is a regression and the exit code bites. The pins are
# exact in both directions — a marker added, a marker lost, and a roster cell
# that retires by improvement all bite (C6 QA P3(1), C8 P3(c)). The counts are
# pinned from the ratified roster (plan Appendix A) with CDT-715-C5 P3-6's
# --log-bg token retiring Main run-log[0]:backgroundColor.
echo "== AC2 spot — the real run on this branch is green (the C7 drift flip)"
AC2_RC=0
bash "$CHECK" >"$WORK/ac2.out" 2>"$WORK/ac2.err" || AC2_RC=$?
if [ "$AC2_RC" -eq 0 ]; then
  ok AC2 "the real run exits 0"
else
  bad AC2 "the real run exits $AC2_RC, expected 0"
  sed 's/^/  /' "$WORK/ac2.err" >&2
fi
if grep -qE ' FAIL$' "$WORK/ac2.out"; then
  bad AC2 "the real run carries a non-roster FAIL row: $(grep -E ' FAIL$' "$WORK/ac2.out" | head -3 | tr '\n' '|')"
else
  ok AC2 "zero non-roster FAIL rows (the checker is an exit-code gate)"
fi
if grep -qxE 'conformance: PASS — [0-9]+ designed-drift row\(s\) rostered' "$WORK/ac2.out"; then
  ok AC2 "the run ends on the PASS verdict with its roster count"
else
  bad AC2 "the run does not end on the PASS verdict: $(tail -1 "$WORK/ac2.out")"
fi

# Per screen: the ratified roster keys plus the live-only class.
cat >"$WORK/ac2.roster" <<'PIN'
Calm 77
ChatFirst 84
Console 78
Kanban 67
Main 77
Mobile 87
Palette 78
RunDetail 75
Timeline 89
Triage 72
PIN
awk '($NF == "ROSTER") && NF >= 5 { c[$1]++ } END { for (s in c) print s, c[s] }' \
  "$WORK/ac2.out" | sort >"$WORK/ac2.roster-got"
if diff -u "$WORK/ac2.roster" "$WORK/ac2.roster-got" >"$WORK/ac2.roster-diff"; then
  ok AC2 "the per-screen ROSTER counts are exact (roster keys + live-only class)"
else
  bad AC2 "the per-screen ROSTER counts moved: $(tr '\n' '|' <"$WORK/ac2.roster-diff")"
fi

# Per role, per screen: the rostered roles' ROSTER buckets — the role's roster
# keys plus its live-only rows. A role's marker count drifting inside one
# screen bites here. Main run-log carries no row: CDT-715-C5 P3-6's --log-bg
# token retired its only roster cell, and the bucket moved to zero.
cat >"$WORK/ac2.roles" <<'PIN'
Calm done-chip 2
Calm run-action-row 1
ChatFirst chat-message 6
ChatFirst notice-card 1
Console run-row 8
Kanban card-action 1
Main primary-action 1
Main run-row 2
Main sidebar-link 11
Main status-pill 10
Mobile card 6
Mobile primary-action 2
Mobile run-status-dot 3
Mobile view-root 10
Palette palette-item 2
Timeline timeline-bar 14
Triage choice-card 3
PIN
awk '($NF == "ROSTER") && NF >= 5 { role = $2; sub(/\[.*/, "", role); c[$1 " " role]++ }
     END { for (k in c) print k, c[k] }' "$WORK/ac2.out" | sort >"$WORK/ac2.roles-got"
awk 'NR == FNR { want[$1 " " $2] = $3; next }
     { got[$1 " " $2] = $3 }
     END { for (k in want) printf "%s %s\n", k, (k in got ? got[k] : 0) }' \
  "$WORK/ac2.roles" "$WORK/ac2.roles-got" | sort >"$WORK/ac2.roles-observed"
if diff -u "$WORK/ac2.roles" "$WORK/ac2.roles-observed" >"$WORK/ac2.roles-diff"; then
  ok AC2 "the per-role ROSTER buckets are exact for the rostered roles"
else
  bad AC2 "the per-role ROSTER buckets moved: $(tr '\n' '|' <"$WORK/ac2.roles-diff")"
fi
# The ratified role vocabulary: a live marker under a name no reference page
# carries (a rename, a new role) surfaces as a ROSTER row outside this list,
# where a count shift alone can hide.
ROLES="board-table card card-action card-progress chat-input chat-message \
chat-thread choice-card command-input console-header detail-header done-chip \
haltpanel-log inbox-item kanban-card kanban-col notice-card palette-dialog \
palette-input palette-item primary-action run-action-row run-list-item run-log \
run-row run-status-dot selected-run session-input session-output sidebar \
sidebar-link status-pill step-track timeline-bar timeline-table \
triage-question view-root"
if awk -v roles="$ROLES" '
    ($NF == "ROSTER") && NF >= 5 {
      role = $2; sub(/\[.*/, "", role)
      n = split(roles, R, " "); good = 0
      for (i = 1; i <= n; i++) if (R[i] == role) good = 1
      if (!good) { print $1 " " $2 ": no reference page names the role"; badline = 1 }
    }
    END { exit badline }' "$WORK/ac2.out" >"$WORK/ac2.vocab.err"; then
  ok AC2 "every ROSTER row names a role the ratified pages carry"
else
  bad AC2 "role vocabulary: $(head -3 "$WORK/ac2.vocab.err" | tr '\n' '|')"
fi
# CDT-715-C2 landed the scope tokens and CDT-715-C8 the markers, and C6c
# retired the last artboard typography rows: the token rows below keep passing,
# and every non-roster Layer B row the run prints is a regression.
for S in Calm Kanban Timeline; do
  if awk -v s="$S" '$1 == s && ($2 == "background" || $2 == "accent" \
        || $2 == "text" || $2 == "font-family") { t++; if ($NF == "PASS") p++ }
      END { exit !(t == 4 && p == 4) }' "$WORK/ac2.out"; then
    ok AC2 "$S passes its four scope token rows (the tokens landed)"
  else
    bad AC2 "$S does not pass all four scope token rows"
  fi
done
if grep -qE '^Calm +[a-z-]+\[[0-9]+\]:data-conf ' "$WORK/ac2.out"; then
  ok AC2 "Layer B measured rows are in the transcript (the container lane ran)"
else
  bad AC2 "no Layer B measured row for Calm"
fi

echo
if [ "$FAILED" -eq 0 ]; then
  echo "check-test: PASS"
  exit 0
fi
echo "check-test: FAIL — a section above failed"
exit 1
