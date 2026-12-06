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
#     is all-PASS (M1 — a fault is never a skip). A fourth staged run shifts a
#     region's x by 10 px: the checker prints the cell[0]:x FAIL row and exits
#     1 (CDT-753-C1).
#   AC5 — the M3 comparison semantics over the same jq program check.sh
#     runs: colour and font exact; size, padding, gap, radius, width, height,
#     x, y within ±2 px; a role on one side and missing on the other is a FAIL
#     row. The ratified roster's two classes ride here too (CDT-753-C3), driven
#     through check.sh's own program: a property key rosters its own screen's
#     fixture-data drift, and a presence key rosters a one-side-only region when
#     the screen's list names it and stays a FAIL when it does not (the tripwire
#     that replaces the live-only class and its count ceilings). The C1
#     placement waiver and the C3 provisional drift_waiver rode this pair until
#     CDT-753-C6 wave 7 deleted both maps: the cases below keep the shape of
#     every token those maps carried and assert it stays a FAIL, so the group
#     bites if a waiver class is ever re-added. Two boundary cases prove the
#     ratified roster
#     cannot absorb placement: a placement token on a presence-listed region
#     stays a FAIL. The section also enforces roster_reasons coverage
#     mechanically: every ratified key and presence region carries a non-empty
#     reason, and a deleted reason line bites as a lane FAIL.
#   AC2 spot — the real check.sh run on this branch exits 0. CDT-715-C7's
#     drift flip turns the ratified designed drift (the roster's two classes —
#     the fixture-data property keys and the presence regions) into the
#     ROSTER verdict, so every
#     FAIL row is a regression and the checker is an exit-code gate (C6 QA
#     P3(3)). The section pins the run exactly: zero non-roster FAIL rows, the
#     per-screen ROSTER count, and the per-role ROSTER bucket for the rostered
#     roles (C6 QA P3(1), C8 P3(c)). Since CDT-753-C1 the pins carried the
#     measured placement drift too (204 rows across 114 waived regions, retired
#     screen by screen through CDT-753-C6: the census is now 0 placement cells),
#     and the
#     bucket table covers every role in the ROSTER class. Since CDT-753-C2 the
#     driver measures only the active view, so the pins cover the visible-only
#     row set, and six assertions name each view's exclusive roles: a region of
#     another view measured anywhere bites by name. Since CDT-753-C3 the section
#     also pins the exact property ROSTER set (the 35 tokens the run rosters), so
#     a roster cell that retires by improvement bites by name.
#   AC3/AC4 placement shift — the substance of the measured-placement case:
#     three real-container runs over a staged live page whose one nav button
#     carries a transform. Each case must land exactly one FAIL row
#     (sidebar-link[0]:x, :y, :height) through the pinned container, check.sh's
#     own jq program, and no non-roster FAIL beyond it (CDT-753-C1).
#   seam (CDT-753-C6-17) — the typed Palette filter, through two real-container
#     runs: the measured palette answers the string the fixture names, and with
#     the seam's write disabled the unfiltered palette faults the run by name.
#   shots (CDT-753-C4) — check.sh --shots DIR: the stubbed run proves the
#     shot-file check bites (exit 1, exactly 10 rows, empty dir) and, with the
#     stub's PNGs present, that the flag adds no stdout byte at all
#     (byte-identical transcripts); the four validation bites exit 2 with no
#     rows; the one real run writes the exact 20-name pair set (the same
#     container runs that measure) and carries the same row-table shape as the
#     AC2 plain run. PNG handling is metadata only — names, test -s, and the
#     signature bytes; agents must not open the PNGs.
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
# CDT-753-C4: the two sanctioned deviations the --shots path adds to the pinned
# invocation (the rw /shots mount and chromium's screenshot action).
have AC4 '-v "$SHOTS_DIR:/shots"' "$CHECK" "the --shots rw mount into /shots"
have AC4 '--screenshot=/shots/' "$CHECK" "the --screenshot action into the /shots mount"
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
src=""; shots=""; shot=""
for a in "\$@"; do
  case "\$a" in
    *:/work:ro) src="\${a%:/work:ro}" ;;
    *:/shots) shots="\${a%:/shots}" ;;
    --screenshot=/shots/*) shot="\${a#--screenshot=/shots/}" ;;
  esac
done
case "\$src" in *ref-*) side=ref ;; *live-*) side=live ;; *) side=probe ;; esac
# CDT-753-C4: STUB_SHOTS=1 makes the stub write a PNG where the --screenshot
# flag points, so the --shots path can prove its row table hermetically.
if [ -n "\$shot" ] && [ "\${STUB_SHOTS:-0}" = 1 ]; then
  printf '\211PNG\r\n\032\nstub-png' >"\$shots/\$shot"
fi
rows='{"rows":[{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":50,"y":60}]}'
if [ "\${STUB_MODE:-pass}" = fail ] && [ "\$side" = live ]; then
  rows='{"rows":[{"role":"cell","i":0,"fontFamily":"JetBrains Mono, monospace","fontSize":"19px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 10px","gap":"11px","borderRadius":"9px","w":320,"h":100,"x":50,"y":60}]}'
fi
if [ "\${STUB_MODE:-pass}" = shift ] && [ "\$side" = live ]; then
  # CDT-753-C1: the live region sits 10 px right of the reference — a placement
  # regression no ratified class covers, so the real checker must FAIL and exit 1.
  rows='{"rows":[{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":60,"y":60}]}'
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

# CDT-753-C1: the placement FAIL → exit-1 proof through the real checker's own
# output and exit path. The stub's live side sits at x+10 on a region no screen
# lists (cell[0] is a synthetic role), so x is the only row that moves.
echo "== AC1 — a placement shift is a FAIL row and bites the exit code"
AC1S_RC=0
STUB_MODE=shift PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" \
  >"$WORK/ac1-shift.out" 2>"$WORK/ac1-shift.err" || AC1S_RC=$?
if [ "$AC1S_RC" -eq 1 ]; then
  ok AC1 "the shifted staged run exits 1"
else
  bad AC1 "the shifted staged run exits $AC1S_RC, expected 1"
fi
if grep -qE '^Calm +cell\[0\]:x +50 +60 +FAIL$' "$WORK/ac1-shift.out"; then
  ok AC1 "the shifted region carries the exact cell[0]:x FAIL row (50 vs 60)"
else
  bad AC1 "no exact cell[0]:x FAIL row in the shifted run: $(grep -E 'cell\[0\]:x' "$WORK/ac1-shift.out" | head -1)"
fi
if grep -qE '^conformance: FAIL — 10 failing row\(s\)$' "$WORK/ac1-shift.out"; then
  ok AC1 "the shift lands exactly one FAIL row per screen (10) in the verdict"
else
  bad AC1 "the shifted verdict is not 10 failing rows: $(tail -1 "$WORK/ac1-shift.out")"
fi

# ------------------------------------------------------------- shots (C4) --
# CDT-753-C4: check.sh --shots DIR. All PNG handling in this lane is metadata
# only — file names, `test -s`, and the 8-byte PNG signature. Agents must not
# open the PNGs; the evidence is the paths and the row table.
echo "== shots — --shots DIR: the stub writes conf-rows but no PNGs (fail closed)"
STUBSHOTS="$WORK/shots-stub"
mkdir -p "$STUBSHOTS"
mk_stub_docker
SHOTS_RC=0
STUB_MODE=pass PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" --shots "$STUBSHOTS" \
  >"$WORK/shots-stub.out" 2>"$WORK/shots-stub.err" || SHOTS_RC=$?
if [ "$SHOTS_RC" -eq 1 ]; then
  ok shots "the stubbed --shots run exits 1 — the shot-file rows bite the exit code"
else
  bad shots "the stubbed --shots run exits $SHOTS_RC, expected 1"
fi
if [ "$(grep -cE '^[A-Za-z]+ +shot-file +a non-empty PNG \(ref\) +absent, empty, or not a PNG +FAIL$' \
    "$WORK/shots-stub.out")" -eq 10 ]; then
  ok shots "exactly one shot-file FAIL row per screen (10 rows, all 10 screens)"
else
  bad shots "expected 10 shot-file FAIL rows, found $(grep -cE ' shot-file ' "$WORK/shots-stub.out")"
fi
if [ "$(grep -cE ' shot-file ' "$WORK/shots-stub.out")" -eq 10 ]; then
  ok shots "no shot-file row beyond the 10 (one per screen, never one per side)"
else
  bad shots "shot-file rows total $(grep -cE ' shot-file ' "$WORK/shots-stub.out"), expected 10"
fi
if grep -qxE 'conformance: FAIL — 10 failing row\(s\)' "$WORK/shots-stub.out"; then
  ok shots "the FAIL verdict counts the shot-file rows"
else
  bad shots "the FAIL verdict does not count the shot-file rows: $(tail -1 "$WORK/shots-stub.out")"
fi
if [ -z "$(ls -A "$STUBSHOTS")" ]; then
  ok shots "the shots dir stays empty — the stub wrote no PNGs"
else
  bad shots "the shots dir carries entries: $(ls -A "$STUBSHOTS" | tr '\n' ' ')"
fi
# The deterministic byte-identity proof (AC2): the same stub run with the
# PNGs present, against the same run with no --shots flag. Byte-for-byte.
AC1SHOTS_RC=0
STUB_MODE=pass PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" \
  >"$WORK/shots-plain.out" 2>"$WORK/shots-plain.err" || AC1SHOTS_RC=$?
if [ "$AC1SHOTS_RC" -eq 0 ]; then
  ok shots "the same stub run without --shots exits 0 (no shot-file rows)"
else
  bad shots "the plain stub run exits $AC1SHOTS_RC, expected 0"
fi
PNGSHOTS="$WORK/shots-png"
mkdir -p "$PNGSHOTS"
STUBP_RC=0
STUB_MODE=pass STUB_SHOTS=1 PATH="$WORK/ac1bin:$PATH" \
  bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" --shots "$PNGSHOTS" \
  >"$WORK/shots-png.out" 2>"$WORK/shots-png.err" || STUBP_RC=$?
if [ "$STUBP_RC" -eq 0 ]; then
  ok shots "the stubbed --shots run with PNGs present exits 0 (no shot-file rows)"
else
  bad shots "the stubbed run with PNGs exits $STUBP_RC, expected 0"
fi
if cmp -s "$WORK/shots-plain.out" "$WORK/shots-png.out"; then
  ok shots "--shots adds no stdout byte at all when the pairs land (byte-identical transcripts)"
else
  bad shots "--shots perturbs the transcript: $(diff "$WORK/shots-plain.out" "$WORK/shots-png.out" | head -4 | tr '\n' '|')"
fi
PNG_SIG=$(printf '\211PNG\r\n\032\n' | od -An -tx1 | tr -d ' \n')
for S in $SCREENS; do
  for side in ref live; do
    printf '%s-%s.png\n' "$S" "$side"
  done
done | sort >"$WORK/shots.want"
if [ "$(find "$PNGSHOTS" -maxdepth 1 -type f | wc -l)" -eq 20 ]; then
  ok shots "the stubbed --shots run writes 20 files into the mounted dir"
else
  bad shots "the stubbed --shots run writes $(find "$PNGSHOTS" -maxdepth 1 -type f | wc -l) files, expected 20"
fi
if find "$PNGSHOTS" -maxdepth 1 -type f -printf '%f\n' | sort | diff -q - "$WORK/shots.want" >/dev/null; then
  ok shots "the stub writes the exact 20 names the flag asks chromium for (<Screen>-<side>.png)"
else
  bad shots "the stub's file names are not the 20 expected names"
fi
STUB_BAD_SIG=""
for f in "$PNGSHOTS"/*.png; do
  [ "$(head -c 8 "$f" | od -An -tx1 | tr -d ' \n')" = "$PNG_SIG" ] || STUB_BAD_SIG="$STUB_BAD_SIG $(basename "$f")"
done
if [ -z "$STUB_BAD_SIG" ]; then
  ok shots "the flag path names a target the run writes as a PNG (signature on all 20)"
else
  bad shots "stub signature misses:$STUB_BAD_SIG"
fi

echo "== shots — --shots DIR: the validation bites exit 2 with empty stdout"
shots_bite() { # label args...
  local label="$1" rc=0 out
  shift
  out=$(bash "$STAGE/control-plane/cmd/chiefd/web/conformance/check.sh" "$@" \
      2>"$WORK/shots-v.out") || rc=$?
  if [ "$rc" -eq 2 ]; then
    ok shots "$label exits 2"
  else
    bad shots "$label exits $rc, expected 2"
  fi
  if [ -z "$out" ]; then
    ok shots "$label prints no rows (validation runs before any output)"
  else
    bad shots "$label printed $(printf '%s' "$out" | wc -l) line(s) of rows"
  fi
  if grep -qF 'usage: check.sh [--shots DIR]' "$WORK/shots-v.out"; then
    ok shots "$label names the usage line"
  else
    bad shots "$label emits no usage line: $(head -2 "$WORK/shots-v.out" | tr '\n' '|')"
  fi
}
shots_bite "--shots with no argument" --shots
shots_bite "--shots on a nonexistent path" --shots "$WORK/shots-nope"
printf 'not a directory\n' >"$WORK/shots-file"
shots_bite "--shots on a file, not a directory" --shots "$WORK/shots-file"
shots_bite "an unrecognized extra argument" --shots "$STUBSHOTS" --bogus
if [ ! -e "$WORK/shots-nope" ]; then
  ok shots "check.sh never creates the shots directory"
else
  bad shots "check.sh created the shots directory it was handed"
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
ITEM='{"role":"status-pill","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}'
ITEM_WIDE='{"role":"status-pill","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":330}'
# The placement pair (CDT-753-C1): the same region with the rect fields the
# driver measures. The rows above carry no rect fields, so their x/y/height
# rows compare two absent values and PASS — placement cases run this pair.
PLA='{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":50,"y":60}'
# The one-side-only regions the ratified presence map carries (each is a real
# region from the run's presence map, so the cases exercise the shipped maps).
# VR1 doubles as the placement-cannot-ride-presence target (C3 decision h): it is
# presence-listed on Main, and wave 7 deleted both waiver maps.
VR1='{"role":"view-root","i":1,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":1265}'
RAR1='{"role":"run-action-row","i":1,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":340}'
# RL5: the runs-aside card the C3 presence map lists on ChatFirst. It carries
# the reference-only case wave 6b moved twice: ruling R3 dropped the Calm
# artboard card the case rode on, and ruling R5 renders the journaled thread, so
# the ChatFirst chat rows are measured on both sides and left the presence map.
# A presence region names a region, not a direction, so a reference-only row on
# it still rosters.
RL5='{"role":"run-list-item","i":5,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":340}'
CA1='{"role":"sidebar","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":34}'
# The matched pair on Main's presence-listed view-root[1] (CDT-753-C3 decision
# h): both sides carry the region, the live side sits 20 px right. The region is
# in Main's presence map, and the program carries no waiver class, so the x row
# must FAIL —
# the ratified roster cannot absorb placement.
VRP_REF='{"role":"view-root","i":1,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":1265,"h":820,"x":0,"y":0}'
VRP_LIVE='{"role":"view-root","i":1,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":1265,"h":820,"x":20,"y":0}'
# The non-fixture property drift CDT-753-C3 waives provisionally (decision b):
# Main's active nav marker is restyled by the live page's own rules, so the
# token rosters on Main and FAILs on a screen that waives no such token.
SL_REF='{"role":"notice-card","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":64}'
SL_LIVE='{"role":"notice-card","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"700","color":"rgb(9, 9, 9)","backgroundColor":"rgb(20, 20, 20)","padding":"4px 8px","gap":"8px","borderRadius":"14px","w":64}'
case_run() { # ac label ref-row live-row token want-verdict assert-no-other-FAIL [screen]
  # The program takes the screen as a named value; an empty one keeps all four
  # ROSTER maps inert, which is what the M3 cases run.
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
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":323,"h":100,"x":50,"y":60}' \
  "cell[0]:width" FAIL 0
# CDT-753-C1: placement — x, y, and height ride the same ±2 px numeric path.
case_run "x +2 px passes" "$PLA" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":52,"y":60}' \
  "cell[0]:x" PASS 1
case_run "x +3 px fails" "$PLA" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":53,"y":60}' \
  "cell[0]:x" FAIL 0
case_run "y +2 px passes" "$PLA" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":50,"y":62}' \
  "cell[0]:y" PASS 1
case_run "y +3 px fails" "$PLA" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":100,"x":50,"y":63}' \
  "cell[0]:y" FAIL 0
case_run "height +2 px passes" "$PLA" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":102,"x":50,"y":60}' \
  "cell[0]:height" PASS 1
case_run "height +3 px fails" "$PLA" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320,"h":103,"x":50,"y":60}' \
  "cell[0]:height" FAIL 0
case_run "skeleton mismatch fails inside tolerance" "$CELL" \
  '{"role":"cell","i":0,"fontFamily":"Inter, sans-serif","fontSize":"1.6em","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "cell[0]:fontSize" FAIL 0
# M2: a role on one side and missing on the other is a FAIL row, not a skip
case_run "role missing from the live side fails" \
  '{"role":"extra","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":320}' \
  "" "extra[0]:data-conf" FAIL 0
case_run "role missing from the reference side fails" "" "$CELL" "cell[0]:data-conf" FAIL 0

# CDT-715-C7 r1, re-derived at CDT-753-C3: the ratified roster's class a — the
# fixture-data property keys — over the same program. A ratified key's drift
# reads ROSTER on its own screen and stays a FAIL on any other; a ratified key
# that matches emits PASS (a cell retires by improvement). The case runs the
# ratified fixture-data key Main status-pill[0]:width, whose reason in
# check.sh's roster_reasons names the pill's state text (C3 decision c).
# Wave 6e retired the case's former key — Calm done-chip[0]:width measures the
# live chip exactly once the amended board prints the shipped chip text with its
# parts flush.
case_run "a roster key rosters its own screen's drift" "$ITEM" "$ITEM_WIDE" \
  "status-pill[0]:width" ROSTER 0 Main
case_run "the same drift on another screen stays a FAIL" "$ITEM" "$ITEM_WIDE" \
  "status-pill[0]:width" FAIL 0 Console
case_run "a roster key that matches emits PASS" "$ITEM" "$ITEM" \
  "status-pill[0]:width" PASS 1 Main
# CDT-753-C1 measured placement; CDT-753-C6 wave 7 deleted the provisional
# placement_waiver map that carried it (the last region, Main selected-run[0],
# paid the drawer's steer composer at wave 6f, ruling 3e92aabf class E5, and
# measured the artboard's 404.17 px). With no waiver class in the program, every
# placement token of a matched pair is compared and counts into the exit code:
# over these synthetic sides the x and y drift rows stay FAIL on the screen that
# once waived the region, on every other screen, and a non-placement property is
# never reached by a region. These cases bite if a waiver class is ever re-added.
PA_REF='{"role":"selected-run","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"6px","w":90,"h":36,"x":1146.09,"y":24}'
PA_LIVE='{"role":"selected-run","i":0,"fontFamily":"Inter, sans-serif","fontSize":"16px","fontWeight":"600","color":"rgb(18, 52, 86)","backgroundColor":"rgb(240, 240, 240)","padding":"4px 8px","gap":"8px","borderRadius":"12px","w":90,"h":36,"x":120.64,"y":42.3}'
case_run "a placement drift rosters nothing with no waiver class (wave 7)" \
  "$PA_REF" "$PA_LIVE" "selected-run[0]:x" FAIL 0 Main
case_run "the same region's y drift stays a FAIL with no waiver class" \
  "$PA_REF" "$PA_LIVE" "selected-run[0]:y" FAIL 0 Main
case_run "the same placement drift on a screen that lists no such region stays a FAIL" \
  "$PA_REF" "$PA_LIVE" "selected-run[0]:x" FAIL 0 Console
case_run "no region class ever covers a non-placement property" \
  "$PA_REF" "$PA_LIVE" "selected-run[0]:borderRadius" FAIL 0 Main
# CDT-753-C3: the ratified roster's class b — the presence keys. The C2
# provisional liveonly_waiver is gone; its regions are ratified into check.sh's
# presence map, joined by the three reference-only regions the old property map
# carried (the last case below). A one-side row rosters only when the screen's
# presence list names its region, in either direction; an unlisted region FAILs,
# so a marker that leaves the measured set bites. Every map stays inert (every
# row a FAIL) when the caller names no screen.
case_run "a live-only row on a listed region rosters" "" "$VR1" \
  "view-root[1]:data-conf" ROSTER 1 Main
case_run "a live-only row on an unlisted region fails" "" "$CELL" \
  "cell[0]:data-conf" FAIL 0 Main
case_run "a reference-only row on a listed region rosters" "$RL5" "" \
  "run-list-item[5]:data-conf" ROSTER 1 ChatFirst
case_run "a reference-only row on a presence region rosters" "$CA1" "" \
  "sidebar[0]:data-conf" ROSTER 1 Kanban
case_run "an empty screen: the live-only row stays a FAIL" "" "$CELL" \
  "cell[0]:data-conf" FAIL 0
case_run "an empty screen: the reference-only row stays a FAIL" "$RAR1" "" \
  "run-action-row[1]:data-conf" FAIL 0
# CDT-753-C3 decision h: the ratified roster cannot absorb placement. Main
# view-root[1] is presence-listed and no waiver class exists, so over
# matched sides with an x drift the presence key must not roster the placement
# row — the guard is the endswith(":data-conf") test in the classification.
case_run "a placement token never rides a presence region" "$VRP_REF" "$VRP_LIVE" \
  "view-root[1]:x" FAIL 0 Main
case_run "the same region's presence row still rosters" "" "$VR1" \
  "view-root[1]:data-conf" ROSTER 1 Main
# CDT-753-C3 decision b carried the provisional drift_waiver, keyed by exact
# token, for the non-fixture property rows. CDT-753-C6 wave 7 deleted that map:
# the case rode Main sidebar-link[0]:fontWeight until ruling R1 put the rail's
# active index on both sides, then ChatFirst notice-card[0]:backgroundColor
# until ruling 3e92aabf class E1 made the notice the artboard's unfilled card.
# With no such class in the program the same drift row stays a FAIL on the screen
# that once waived the token — the form below is the deleted-map case, and it
# bites if a waiver class is ever re-added.
case_run "a non-fixture property drift rosters nothing with no waiver class" \
  "$SL_REF" "$SL_LIVE" "notice-card[0]:backgroundColor" FAIL 0 ChatFirst
case_run "the same property token on a screen that ratifies no such key stays a FAIL" \
  "$SL_REF" "$SL_LIVE" "notice-card[0]:backgroundColor" FAIL 0 Console
case_run "an empty screen: the property token stays a FAIL" \
  "$SL_REF" "$SL_LIVE" "notice-card[0]:backgroundColor" FAIL 0

# CDT-753-C3 decision f: roster_reasons coverage, enforced mechanically. Slice
# the three ratified maps out of check.sh's program into a defs-only probe: every
# roster property key and every presence region must carry a non-empty reason,
# and no reason may key a region neither map lists. The lane never hand-verifies
# the entries; it enforces the invariant.
# CDT-753-C6 wave 7 (T11): the program carries no waiver class. C1's
# placement_waiver and C3's drift_waiver are deleted from check.sh, so a FAIL row
# reaches ROSTER only through the two ratified classes below.
if grep -qE '^def (placement_waiver|drift_waiver)[ :]' "$WORK/cmp.jq"; then
  bad AC5 "check.sh still defines a waiver map — wave 7 deleted both (SPEC-048 § CDT-753-C6)"
else
  ok AC5 "the comparison program defines no waiver map (wave 7 deleted both)"
fi
awk '/^def roster: \{/{f = 1} /^def presence: \{/{f = 1} /^def roster_reasons: \{/{f = 1}
     f{print} f && /^\};/{f = 0}' "$WORK/cmp.jq" >"$WORK/c5defs.jq"
if [ "$(grep -c '^def ' "$WORK/c5defs.jq")" -ne 3 ]; then
  bad AC5 "the reason probe sliced $(grep -c '^def ' "$WORK/c5defs.jq") maps from check.sh, expected 3"
else
  cat >>"$WORK/c5defs.jq" <<'PROBE' || bad AC5 "the reason probe program could not be written"
(roster) as $R | (presence) as $P | (roster_reasons) as $RR |
[ ($R | keys[]) as $s
  | ($R[$s][] as $k | (($RR[$s][$k] // "") | length > 0)
       | if . then empty else "\($s) \($k): property key with no reason" end),
    ($P[$s][] as $r | (($RR[$s][$r] // "") | length > 0)
       | if . then empty else "\($s) \($r): presence region with no reason" end),
    (($RR[$s] | keys) - ($R[$s] + $P[$s]) | .[]
       | "\($s) \(.): a reason for no rostered key") ]
| .[]
PROBE
  if jq -nrc -f "$WORK/c5defs.jq" >"$WORK/c5reasons.out"; then
    if [ -s "$WORK/c5reasons.out" ]; then
      bad AC5 "ratified keys without a reason: $(head -3 "$WORK/c5reasons.out" | tr '\n' '|')"
    else
      ok AC5 "every ratified property key and presence region carries a reason"
    fi
  else
    bad AC5 "the reason probe program failed to run"
  fi
  # CDT-753-C6 wave 7 (T11): the ratified map sizes are pinned by count, so a key
  # that joins a map, or leaves one, bites as a lane FAIL next to the coverage
  # above. Wave 7 retired the inert presence keys — a key no row of the real run
  # matches (rule (b)) — with their roster_reasons entries: presence 218 → 112
  # and roster_reasons 240 → 134 over the 22 ratified property keys.
  { awk '/^def roster: \{/{f = 1} /^def presence: \{/{f = 1} /^def roster_reasons: \{/{f = 1}
         f{print} f && /^\};/{f = 0}' "$WORK/cmp.jq"
    printf '%s\n' 'roster as $R | presence as $P | roster_reasons as $RR
      | "\([$R[] | length] | add) \([$P[] | length] | add) \([$RR[] | length] | add)"'
  } >"$WORK/c5sizes.jq"
  SIZES=$(jq -nrc -f "$WORK/c5sizes.jq" 2>/dev/null || echo "the size probe failed")
  if [ "$SIZES" = "22 112 134" ]; then
    ok AC5 "the ratified maps carry the wave-7 sizes (22 keys, 112 regions, 134 reasons)"
  else
    bad AC5 "the ratified map sizes moved: [$SIZES], expected [22 112 134]"
  fi
  # The mutation bite: a key with no reason is a lane FAIL, never silent. Delete
  # one reason line (the fixture guard proves exactly one line matches) and the
  # probe must name that key.
  MUT='    "status-pill[0]:width": '
  if [ "$(grep -cF -- "$MUT" "$WORK/c5defs.jq")" -ne 1 ]; then
    bad AC5 "the mutation target is not exactly one reason line ($(grep -cF -- "$MUT" "$WORK/c5defs.jq") matches)"
  else
    grep -vF -- "$MUT" "$WORK/c5defs.jq" >"$WORK/c5defs_mut.jq"
    if [ "$(wc -l <"$WORK/c5defs_mut.jq")" -ge "$(wc -l <"$WORK/c5defs.jq")" ]; then
      bad AC5 "the mutation did not shorten the probe program"
    elif jq -nrc -f "$WORK/c5defs_mut.jq" >"$WORK/c5reasons_mut.out"; then
      if grep -qF 'Main status-pill[0]:width' "$WORK/c5reasons_mut.out"; then
        ok AC5 "a deleted reason line bites: the probe names Main status-pill[0]:width"
      else
        bad AC5 "the mutated probe stayed silent: $(head -3 "$WORK/c5reasons_mut.out" | tr '\n' '|')"
      fi
    else
      bad AC5 "the mutated probe program failed to run"
    fi
  fi
fi

# ------------------------------------------------------- AC2 spot assertion --
# CDT-715-C7's drift flip: the real run is green. Every designed-drift row is
# rostered, so a FAIL row is a regression and the exit code bites. The pins are
# exact in both directions — a marker added, a marker lost, and a roster cell
# that retires by improvement all bite (C6 QA P3(1), C8 P3(c)). The counts are
# pinned from the ratified roster (plan Appendix A) with CDT-715-C5 P3-6's
# --log-bg token retiring Main run-log[0]:backgroundColor, the 204 placement
# rows CDT-753-C1 measures (204 across 114 waived regions), and the visible-only
# row set CDT-753-C2 measures (the driver drops every folded and zero-box
# element, so a one-side region is a per-region map, not a count). CDT-753-C3
# re-derives the roster over that row set: 480 rows = 204 placement cells + 219
# presence regions + 57 property tokens (40 ratified fixture-data keys and 17
# provisional drift_waiver tokens). The row set does not move, so the pins below
# are byte-identical to C2's; only their classifying source moves.
# CDT-753-C6 wave 4 re-records the fixture to the dataset the ratified
# artboards depict (operator ruling option 1, with the H4 halt-kind
# re-derivation), so the row set moves: 319 rows = 158 placement cells + 125
# presence regions + 36 property tokens. Wave 4's artboard amend retired 12
# property tokens and 1 placement cell. Wave 5's view-fold guard
# (`body [data-conf][hidden]`, the last rule of style.css) folds every
# non-active view out of the flow, so the 92 rows a folded view measured stop
# existing and Main view-root[0]:height closes; the phone's 390 frame retires
# Mobile's 7 drift_waiver widths and the card height that measured on the
# stretched frame; the Main head, header-row, and log-window rules close 5 more
# placement cells (the head's y, the table's y, the first row's y, and the
# drawer's y and height) and retire its selected-run[0] waiver region; the
# RunDetail header dock plus the artboard's line boxes close 18 more (the root's
# y, the head's y and height, the four fact cards' y and height, the output
# panel's y, and 9 journal cells) and retire 7 more regions; the timeline's
# header dock, its 42 px head, and the artboard's normal leading close 11 more
# (the root's y, the table's y and height, all 6 bar y, the pane's y, and the
# step track's height) and retire 2 more; the console's dock plus the artboard's
# own leading close 4 more (the root's y, the bar's y and height, the pane's
# selected-run y) and retire 2 more; the board's dock closes its root y (the one
# placement cell its nine-column board can close). Wave 5b's ruling Q1 amends
# the Palette board to the four-ticket cdt-67 state the seam types, which closes
# 4 placement cells (the four Action rows' y) and retires the palette-item[3]
# presence region; ruling Q2 puts the console rows in the board's urgency order,
# which retires the two Console row-background keys; ruling Q3 amends the Triage
# head row to the parked halt's two-line state reading, which closes its height
# cell and retires the inbox-item[1] placement region. Wave 6a pays the phone its
# artboard's own head foot (76), state line, and hero-to-list gap, which closes
# Mobile's last 10 placement cells and empties its placement row; the run page's
# journal prints each row's own clock ts in the artboard's 64 px time cell with
# its body on one line, and the Run options record moves under the two columns,
# which closes RunDetail's 6 cells and empties its row too. Wave 6a makes the
# phone's rail the artboard's nav box — the full 820 column, its head above the
# first row and its foot at its own bottom — which closes Main's sidebar cells
# and retires its placement region, and gives the chat aside its artboard's
# "Runs" head with each card's facts line under its title, which closes the five
# run-list-item rows. The Console's journal rows print their payload on the
# row's own line (the note folds behind the ellipsis), which retires three
# height rows from the roster. Wave 6b's ruling R3 drops the Calm artboard's
# second Needs-you card (the run you stopped, which the product's needs gate
# excludes), which retires the Calm run-action-row[1] presence region: the
# census is now 246 rows = 88 placement cells + 123 presence regions + 35
# property tokens. Wave 6b's Timeline ruling re-derives the six lane records
# through the product's window math, which closes the three lane x cells and
# retires 8 property tokens: 235 rows = 85 placement cells + 123 presence
# regions + 27 property tokens. Wave 6b's ruling R5 then makes the chat thread
# the journal's — GET /v1/chat — so the artboard's second and third bubbles
# measure on both sides (2 presence regions retire) and enter the placement
# class: the census is now 247 rows = 91 placement cells + 121 presence
# regions + 35 property tokens. Wave 6b's ruling R1 (CDT-759 89ce7d3b) pairs the
# product and the board on the run table: the product's state and host columns
# clip to one line and the board's pill rows quote the shipped readings, so 20
# placement cells close, 14 Main placement regions retire, the rail's 8 tokens
# and the verb's width retire from drift_waiver, and the rail's 3 live-only nav
# regions leave the presence map: 209 rows = 70 placement cells + 118 presence
# regions + 21 property tokens. The wave-6b ruling R5 residual then amends the
# ChatFirst bubble rows to the product authorship order (the operator's row
# first, as the thread record lists it), which closes the two bubble x cells and
# retires 7 property tokens (the swapped pair's background, radius, and width on
# both sides): 200 rows = 68 placement cells + 118 presence regions + 14
# property tokens. Wave 6c's R2 ruling (CDT-759, operator, 2026-12-05) folds
# every non-default run state into the artboard's four columns, which pairs the
# product's cards with the board's by index: 8 Kanban placement cells close (the
# six card x cells, the progress track's x, and the action row's x), the five
# extra column regions draw no live row at all (kanban-col[4..8] leave the run),
# and the sanctioned toggle row (class R2-toggle) joins both sides carrying 6 y
# cells: 193 rows = 66 placement cells + 113 presence regions + 14 property
# tokens. The ruling puts that row at the live box, so the amended artboard draws
# it at y 159.86: the 6 y cells close and their 6 waiver keys retire with them —
# 187 rows = 60 placement cells + 113 presence regions + 14 property tokens.
# Wave 6d (ruling R4, CDT-759 comment a0b50390) makes the Console list flat: the
# run rows, the journal rows, and the command input land on the artboard, so 13
# Console placement keys retire (run-row[0..5], journal-row[0..5],
# command-input[0]) and the sanctioned toggle row (class R4-toggle) joins both
# sides at the live box y 300 measuring clean:
# 174 rows = 47 placement cells + 113 presence regions + 14 property tokens.
# Wave 6e (ruling 1335dbf0, class E1 + E8) takes the author-label line out of
# the thread's bubbles and gives the operator's bubble the artboard's #fff: 5
# ChatFirst placement cells close (chat-message[0]:height, chat-message[1]:y +
# :height, notice-card[0]:y, chat-message[2]:height), chat-message[0] and
# chat-message[1] retire from placement_waiver, and chat-message[0]:color
# retires from the ratified roster by improvement:
# 168 rows = 42 placement cells + 113 presence regions + 13 property tokens.
# Wave 6e (class E2) starts the Timeline lane column where the artboard draws it
# and makes the picked pane's verb row the artboard's one 34 px row: 5 placement
# cells close (timeline-bar[0..2]:x, selected-run[0]:height, step-track[0]:y),
# the 4 keys retire, and the two bar widths the lane's 3 px rule had inflated
# (timeline-bar[0]:width, timeline-bar[1]:width) retire from the ratified roster
# by improvement:
# 161 rows = 37 placement cells + 113 presence regions + 11 property tokens.
# Wave 6e (class E3) puts the Triage column's label lines on the artboard's
# leading and keeps an inbox row's fact line a line the row can measure: 5
# placement cells close (haltpanel-log[0]:y + :height, inbox-item[2]:height,
# inbox-item[3]:y + :height) and all 3 Triage keys retire:
# 156 rows = 32 placement cells + 113 presence regions + 11 property tokens.
# Wave 6e (class E4) reflows the Calm chip row: the amended board's Working-now
# records print the shipped card, so the board's grid measures the live's row,
# and the page takes the artboard's label box, 12 px chip gap, and flush chips.
# 3 placement cells close, both Calm keys retire, and both chip widths retire
# from the ratified roster by improvement:
# 151 rows = 29 placement cells + 113 presence regions + 9 property tokens.
# Wave 6e (classes E5+E7) puts the drawer's column on the artboard's stack — the
# 16 px rhythm, the slug and title as one 40 px head record, the fact grid at
# 13 px lines — and amends the board's drawer rows to the picked run:
# run-log[0]:y closes exactly on 247 and its key retires, the picked row's and
# the running row's background tokens retire by improvement (the board washes
# both, the page takes the artboard's #F5F7FF), and selected-run[0]:height joins
# the map at −38.45 — the artboard's drawer pays a steer composer the board
# drawer has no counterpart for, which is the same drift the top of the log
# carried before the fix:
# 150 rows = 29 placement cells + 113 presence regions + 8 property tokens.
# Wave 6e (class E6) takes the palette's foot off the page's global footer
# margin (2rem = 32 px) and onto its own line box (+2.4 px): every list row
# already measured the artboard, so the dialog box closes and its region retires
# — the Palette map is empty:
# 149 rows = 28 placement cells + 113 presence regions + 8 property tokens.
# Wave 6f (classes K1-K6 + the fold HALT, ruling 3e92aabf) closes the Kanban
# map: the count line leaves the head, the view takes the board's 22 px rhythm
# and drops the 1.6rem section margins, the columns stretch in the flexing grid
# row, the pill rides the folded card only inside the board's 18 px top line, the
# card chip takes the board's 28 px, and the amended card rows quote the fixture
# (the attempt subject, the shipped age words, the `no host named` host, the
# halted run's three verbs) with the stopped run in Done. 24 placement cells
# close and all 12 Kanban regions retire; the amended fold shape leaves the
# board with one verb row, so the reference-only card-action[1] row goes with it:
# 124 rows = 4 placement cells + 112 presence regions + 8 property tokens.
# Wave 6f (class C1, ruling 3e92aabf) folds the Console's v1 Halts/Queue/Checks
# panels and the lifecycle graph behind ONE disclosure toggle, collapsed by
# default and saved per viewer, and the amended board draws that row: the view
# root measures the artboard's 820 px and Console's last region retires — the
# Console map is empty:
# 123 rows = 3 placement cells + 112 presence regions + 8 property tokens.
# The pins below carry that census.
# Wave 6f (class E1, ruling 3e92aabf) rebuilds the ChatFirst notice as the
# board's 3-part card — head, the run's own reading, the gate's verbs — on the
# artboard's unfilled bordered box: the card measures 137.5, the bubble under it
# lands on the artboard's y, and the fill leaves the box, so both ChatFirst
# regions and the last drift_waiver token retire — both waiver maps are empty:
# 120 rows = 1 placement cell + 112 presence regions + 7 property tokens.
# Wave 6f (class E5, ruling 3e92aabf) pays the board drawer's steer composer:
# the label leads a one-line field and Send steer leads the verb row, as the
# artboard draws them, so the drawer measures the artboard's 404.17 px and
# Main selected-run[0] retires — placement_waiver is empty with it:
# 119 rows = 0 placement cells + 112 presence regions + 7 property tokens.
# The AC5 rect census (411 placement rows, 548 rect-token rows over 137 matched
# pairs) holds — the composer ships no data-conf marker, as the artboard's
# composer carries none.
# Wave 7 (task C6-13) is checker work, not product work, so the row set does not
# move: it deletes both empty waiver maps and their two classification arms, and
# retires the 106 inert presence keys with their roster_reasons entries. The
# census is unchanged at 119 rows = 0 placement cells + 112 presence regions +
# 7 property tokens, and the 112 presence rows are byte-identical: no region the
# lane measures lost an entry, and the checker's row format and exit contract are
# untouched.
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

# Per screen: the ratified roster's two classes (the fixture-data property keys
# and the presence regions, CDT-753-C3). CDT-753-C1's placement-waiver rows and
# CDT-753-C3's drift_waiver rows rode these counts until CDT-753-C6 wave 7
# deleted both maps: the census is now 0 placement cells and 7 ratified property
# tokens.
cat >"$WORK/ac2.roster" <<'PIN'
Calm 11
ChatFirst 11
Console 10
Kanban 10
Main 2
Mobile 15
Palette 25
RunDetail 10
Timeline 14
Triage 11
PIN
awk '($NF == "ROSTER") && NF >= 5 { c[$1]++ } END { for (s in c) print s, c[s] }' \
  "$WORK/ac2.out" | sort >"$WORK/ac2.roster-got"
if diff -u "$WORK/ac2.roster" "$WORK/ac2.roster-got" >"$WORK/ac2.roster-diff"; then
  ok AC2 "the per-screen ROSTER counts are exact (the ratified roster's two classes)"
else
  bad AC2 "the per-screen ROSTER counts moved: $(tr '\n' '|' <"$WORK/ac2.roster-diff")"
fi

# Per role, per screen: every screen's full ROSTER bucket table — each role's
# ratified property keys, its presence rows, and (CDT-753-C1) its placement-waiver
# rows. C1 measures placement, so the table covers every role, not only the
# ratified roster's: 114 waived regions join the buckets. CDT-753-C6 retires a
# region from placement_waiver as its placement closes, so a closed region's
# count drops out of these buckets and the map's region count moves with them.
# C2 measures only the
# active view, so the table is the visible-only set: 40 buckets after wave 6f
# retires the Kanban kanban-col, kanban-card, card-progress, and card-action
# buckets, the ChatFirst chat-message and notice-card
# buckets, and the Main selected-run bucket — the drawer's steer composer pays
# the artboard's box, so the region measures clean and rosters nothing. The
# board's rhythm, the stretched grid row, the folded pill, the
# 28 px chip, and the fixture-quoted card rows measure clean at the artboard's
# boxes, and the notice card measures the artboard's own box, so those regions
# roster nothing. Wave 6e retired the Timeline
# selected-run and step-track buckets, the Triage haltpanel-log and inbox-item
# buckets, and the Calm done-chip bucket — the lane
# column, the pane's verb row, the halt panel, the inbox rows, and the chip row
# measure clean at the artboard's boxes, so
# those regions roster nothing. Wave 6d retired the Console command-input, journal-row, and
# run-row buckets — the flat
# list measures clean at the artboard's boxes, so those regions roster nothing.
# Wave 6c retired the Kanban toggle row's two buckets — the row at the live box
# measures clean, so it rosters nothing. Wave 5b retired the Palette action-row and
# palette-item buckets (the amended board
# draws the same four cdt-67 ticket chips the live palette lists). Before that,
# wave 5
# folds every non-active view out of the page and the RunDetail head, RunDetail
# fact-card, timeline table, console bar, and console selected-run regions
# close. C3 re-derives
# the roster over the same row set, so the table is byte-identical to C2's. A
# role's marker count drifting
# inside one screen bites here, in both directions: the run's bucket count is
# pinned too, so a new (screen, role) bucket bites as hard as a moved count.
cat >"$WORK/ac2.roles" <<'PIN'
Calm card 1
Calm sidebar 1
Calm sidebar-link 8
Calm view-root 1
ChatFirst run-list-item 1
ChatFirst sidebar 1
ChatFirst sidebar-link 8
ChatFirst view-root 1
Console sidebar 1
Console sidebar-link 8
Console view-root 1
Kanban sidebar 1
Kanban sidebar-link 8
Kanban view-root 1
Main run-action-row 1
Main view-root 1
Mobile card 1
Mobile run-action-row 1
Mobile run-status-dot 3
Mobile sidebar 1
Mobile sidebar-link 8
Mobile view-root 1
Palette board-table 1
Palette primary-action 1
Palette run-row 6
Palette sidebar 1
Palette sidebar-link 8
Palette status-pill 6
Palette view-root 2
RunDetail sidebar 1
RunDetail sidebar-link 8
RunDetail view-root 1
Timeline sidebar 1
Timeline sidebar-link 8
Timeline timeline-bar 4
Timeline view-root 1
Triage choice-card 1
Triage sidebar 1
Triage sidebar-link 8
Triage view-root 1
PIN
awk '($NF == "ROSTER") && NF >= 5 { role = $2; sub(/\[.*/, "", role); c[$1 " " role]++ }
     END { for (k in c) print k, c[k] }' "$WORK/ac2.out" | sort >"$WORK/ac2.roles-got"
awk 'NR == FNR { want[$1 " " $2] = $3; next }
     { got[$1 " " $2] = $3 }
     END { for (k in want) printf "%s %s\n", k, (k in got ? got[k] : 0) }' \
  "$WORK/ac2.roles" "$WORK/ac2.roles-got" | sort >"$WORK/ac2.roles-observed"
if diff -u "$WORK/ac2.roles" "$WORK/ac2.roles-observed" >"$WORK/ac2.roles-diff"; then
  ok AC2 "the per-role ROSTER buckets are exact for every rostered role"
else
  bad AC2 "the per-role ROSTER buckets moved: $(tr '\n' '|' <"$WORK/ac2.roles-diff")"
fi
# The bucket set itself: a new (screen, role) bucket in the run is a marker the
# pin has never seen, and the observed table above only walks the pinned keys.
if [ "$(wc -l <"$WORK/ac2.roles-got")" -eq "$(wc -l <"$WORK/ac2.roles")" ]; then
  ok AC2 "the run carries exactly the $(wc -l <"$WORK/ac2.roles") pinned (screen, role) buckets"
else
  bad AC2 "the run carries $(wc -l <"$WORK/ac2.roles-got") (screen, role) buckets, expected $(wc -l <"$WORK/ac2.roles")"
fi
# CDT-753-C3 (plan decision g): the exact property ROSTER set — every property
# token the run rosters: the ratified roster's fixture-data keys (the 17
# provisional drift_waiver tokens C3 carried retired screen by screen through
# CDT-753-C6; wave 7 deleted that map). Placement cells are :x|:y|:height and
# presence rows are :data-conf, both filtered out here. C7's retirement
# mechanism, pinned from the implemented run's own output (the C3 plan's
# Appendix A derives this table; never hand-copied). It bites three ways: a
# roster key that PASSes shrinks the set (retire it from roster, drift_waiver,
# and roster_reasons by improvement); a retired key that regresses re-widens it
# and the zero-FAIL assertion above names the token; a new token appears and the
# diff names it. The count pin and the bucket table above cover the presence and
# placement classes, where this set pin does not reach.
cat >"$WORK/ac2.props" <<'PIN'
Mobile run-status-dot[1]:backgroundColor
Mobile run-status-dot[3]:backgroundColor
Timeline timeline-bar[1]:backgroundColor
Timeline timeline-bar[1]:color
Timeline timeline-bar[5]:backgroundColor
Timeline timeline-bar[5]:color
Triage choice-card[0]:backgroundColor
PIN
awk '($NF == "ROSTER") && NF >= 5 && $2 !~ /:(x|y|height|data-conf)$/ \
     { print $1, $2 }' "$WORK/ac2.out" | sort >"$WORK/ac2.props-got"
if diff -u "$WORK/ac2.props" "$WORK/ac2.props-got" >"$WORK/ac2.props-diff"; then
  ok AC2 "the property ROSTER set is exact (the ratified fixture-data keys)"
else
  bad AC2 "the property ROSTER set moved: $(tr '\n' '|' <"$WORK/ac2.props-diff")"
fi
if [ "$(wc -l <"$WORK/ac2.props-got")" -eq 7 ]; then
  ok AC2 "the run rosters exactly the 7 pinned property tokens"
else
  bad AC2 "the run rosters $(wc -l <"$WORK/ac2.props-got") property tokens, expected 7"
fi
# The pin's per-screen split, pinned from the C3 census (Kanban, RunDetail, and
# Console carry no property row: Console's two row-background keys retire by
# improvement at wave 5b's ruling Q2, Main's rail and pill tokens retire at
# ruling R1, ChatFirst's notice-card colour retires at ruling 3e92aabf class E1,
# and the rest are presence regions only).
if awk 'BEGIN{
      split("Main:0 Console:0 Timeline:4 ChatFirst:0 Mobile:2 Calm:0 Triage:1 \
Palette:0 Kanban:0 RunDetail:0", W, " ")
      for (i in W) { split(W[i], kv, ":"); want[kv[1]] = kv[2] + 0 }
    }
    { got[$1]++ }
    END {
      for (k in want) if (got[k] + 0 != want[k]) { print k " pins " got[k] + 0 ", expected " want[k]; bad = 1 }
      t = 0; for (k in got) t += got[k]
      if (t != 7) { print "the pin carries " t " property tokens, expected 7"; bad = 1 }
      exit bad
    }' "$WORK/ac2.props" >"$WORK/ac2.props.split.err"; then
  ok AC2 "the property pin splits the 7 tokens per the census (Mobile 2, Timeline 4, Triage 1)"
else
  bad AC2 "the property pin split: $(tr '\n' '|' <"$WORK/ac2.props.split.err")"
fi
# CDT-753-C6 wave 7 (T11): no presence key is inert. A presence key ratifies a
# region the run measures on one side, so it must match a :data-conf ROSTER row.
# A key with no row is a region the artboard lacks while the live page draws no
# measured copy of it either — surplus by rule (b), retired with its reason.
# Wave 7 retired 106 such keys; this assertion keeps the map clean from here: a
# region that leaves the measured set later bites by name.
awk '/^def presence: \{/{f = 1} f{print} f && /^\};/{f = 0}' "$WORK/cmp.jq" >"$WORK/ac2.presence.jq"
{ cat "$WORK/ac2.presence.jq"
  printf '%s\n' 'presence as $P | [ $P | keys[] as $s | $P[$s][] | "\($s) \(.)" ] | .[]'
} >"$WORK/ac2.pkeys.jq"
jq -nrc -f "$WORK/ac2.pkeys.jq" | sort >"$WORK/ac2.pkeys"
awk '$NF == "ROSTER" && $2 ~ /:data-conf$/ { r = $2; sub(/:data-conf$/, "", r); print $1, r }' \
  "$WORK/ac2.out" | sort -u >"$WORK/ac2.prows"
if diff -u "$WORK/ac2.pkeys" "$WORK/ac2.prows" >"$WORK/ac2.pkeys-diff"; then
  ok AC2 "every presence key matches a rostered :data-conf row, and every such row names a key ($(wc -l <"$WORK/ac2.pkeys") keys)"
else
  bad AC2 "presence keys and the run's presence rows disagree: $(head -6 "$WORK/ac2.pkeys-diff" | tr '\n' '|')"
fi
# CDT-753-C2: measuring the active view means a section-level fold (the console,
# the timeline, the run page, the palette overlay, the chat, the triage panel)
# must leave no rows at all on a foreign screen. Each role below belongs to one
# view: the run names it on that screen and nowhere else, so a hidden view
# measured anywhere bites by name, not by total. The presence bite follows the
# bucket pin: a region whose every placement row is clean retires its waiver and
# rosters nothing (RunDetail fact-card since wave 5), so a pinned 0 bucket is
# silence, while a positive bucket must be seen at home.
for pair in "command-input Console" "timeline-bar Timeline" "fact-card RunDetail" \
    "palette-item Palette" "run-list-item ChatFirst" "choice-card Triage"; do
  read -r role home <<<"$pair"
  if awk -v role="$role" -v home="$home" '
      NR == FNR { if ($1 == home && $2 == role) pinned = $3 + 0; next }
      ($NF == "ROSTER") && NF >= 5 { r = $2; sub(/\[.*/, "", r)
        if (r == role) { if ($1 == home) own++; else { print $1 " " $2; bad = 1 } } }
      END { exit (bad || (pinned > 0 && own == 0)) }' \
      "$WORK/ac2.roles" "$WORK/ac2.out" >"$WORK/ac2.home.err"; then
    ok AC2 "$role ROSTER rows land only on $home (the $home view stays folded)"
  else
    bad AC2 "$role ROSTER rows outside $home, or missing from it: $(tr '\n' ' ' <"$WORK/ac2.home.err")"
  fi
done
# The ratified role vocabulary: a live marker under a name no reference page
# carries (a rename, a new role) surfaces as a ROSTER row outside this list,
# where a count shift alone can hide. The list is the union of the generator's
# per-screen role tables (the Go twin's layerABaselines.roles). CDT-753-C1's
# full bucket pin puts every role in the ROSTER class, which exposes the three
# roles this list left out: Palette action-row, RunDetail fact-card, and
# Console/RunDetail journal-row.
ROLES="action-row board-table card card-action card-progress chat-input \
chat-message chat-thread choice-card command-input console-header console-toggle \
console-toggles \
detail-header done-chip fact-card haltpanel-log inbox-item journal-row \
kanban-card kanban-col kanban-toggle kanban-toggles notice-card palette-dialog \
palette-input palette-item \
primary-action run-action-row run-list-item run-log run-row run-status-dot \
selected-run session-input session-output sidebar sidebar-link status-pill \
step-track timeline-bar timeline-table triage-question view-root"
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

# --------------------------------------------- shots (C4), real end-to-end --
# The one real --shots run: the 20 same-run PNGs land in the operator's dir.
# Metadata only — names, test -s, and the signature bytes; agents must not open
# the PNGs. The unperturbed-output proof is byte-for-byte on the hermetic pair
# above; between two real runs the measured columns carry sub-pixel jitter (the
# plan's Risk 1: a Timeline placement x reads 1043.25 then 1043.23), so this
# pair compares the row-table shape — the screen, token, and verdict of every
# line, in order, plus the line count.
echo "== shots — --shots DIR: the real run writes the 20-file pair set (metadata only)"
SHOTS="$WORK/shots"
mkdir -p "$SHOTS"
SHOTS_R_RC=0
bash "$CHECK" --shots "$SHOTS" >"$WORK/shots.out" 2>"$WORK/shots.err" || SHOTS_R_RC=$?
if [ "$SHOTS_R_RC" -eq 0 ]; then
  ok shots "the real --shots run exits 0"
else
  bad shots "the real --shots run exits $SHOTS_R_RC, expected 0"
  sed 's/^/  /' "$WORK/shots.err" >&2
fi
PNG_SIG=$(printf '\211PNG\r\n\032\n' | od -An -tx1 | tr -d ' \n')
for S in $SCREENS; do
  for side in ref live; do
    printf '%s-%s.png\n' "$S" "$side"
  done
done | sort >"$WORK/shots.want"
find "$SHOTS" -maxdepth 1 -type f -printf '%f\n' | sort >"$WORK/shots.got"
if diff -u "$WORK/shots.want" "$WORK/shots.got" >"$WORK/shots-diff"; then
  ok shots "the shots dir carries exactly the 20 expected names (10 screens x 2 sides)"
else
  bad shots "the shots file set moved: $(tr '\n' '|' <"$WORK/shots-diff")"
fi
EMPTY_SHOT=""
BAD_SIG=""
for f in "$SHOTS"/*.png; do
  [ -s "$f" ] || EMPTY_SHOT="$EMPTY_SHOT $(basename "$f")"
  [ "$(head -c 8 "$f" | od -An -tx1 | tr -d ' \n')" = "$PNG_SIG" ] || BAD_SIG="$BAD_SIG $(basename "$f")"
done
if [ -z "$EMPTY_SHOT" ]; then
  ok shots "every PNG is non-empty (test -s)"
else
  bad shots "empty PNGs:$EMPTY_SHOT"
fi
if [ -z "$BAD_SIG" ]; then
  ok shots "every PNG starts with the 8-byte PNG signature"
else
  bad shots "PNG signature misses:$BAD_SIG"
fi
if cmp -s <(awk '{ print $1, $2, $NF }' "$WORK/shots.out") \
    <(awk '{ print $1, $2, $NF }' "$WORK/ac2.out"); then
  ok shots "the --shots run's row table (screen, token, verdict) is identical to the plain AC2 run"
else
  bad shots "the --shots row table moved: $(diff <(awk '{ print $1, $2, $NF }' "$WORK/ac2.out") \
    <(awk '{ print $1, $2, $NF }' "$WORK/shots.out") | head -6 | tr '\n' '|')"
fi
if [ "$(wc -l <"$WORK/shots.out")" -eq "$(wc -l <"$WORK/ac2.out")" ]; then
  ok shots "the two runs carry the same number of transcript lines"
else
  bad shots "line counts moved: --shots $(wc -l <"$WORK/shots.out") vs plain $(wc -l <"$WORK/ac2.out")"
fi
if grep -qF 'agents must not open the PNGs' "$WORK/shots.err"; then
  ok shots "the run states the no-open rule on stderr"
else
  bad shots "the run emits no no-open rule on stderr"
fi
# Evidence for the shape guard: a plain-vs-plain pair moves the same way, so
# the byte diff between two real runs measures the engine, not the flag.
AC2B_RC=0
bash "$CHECK" >"$WORK/ac2b.out" 2>"$WORK/ac2b.err" || AC2B_RC=$?
if [ "$AC2B_RC" -ne 0 ]; then
  bad shots "the second plain run exits $AC2B_RC, expected 0"
elif cmp -s "$WORK/ac2.out" "$WORK/ac2b.out"; then
  ok shots "the two plain runs are byte-identical (no measured jitter on this engine)"
else
  ok shots "the two plain runs differ by $(diff "$WORK/ac2.out" "$WORK/ac2b.out" | grep -c '^<') line(s) of measured values — pre-existing jitter, not the flag"
fi
if cmp -s <(awk '{ print $1, $2, $NF }' "$WORK/ac2.out") \
    <(awk '{ print $1, $2, $NF }' "$WORK/ac2b.out"); then
  ok shots "the two plain runs carry the same row-table shape (the guard is the shape)"
else
  bad shots "the row-table shape moves between two plain runs: $(diff <(awk '{ print $1, $2, $NF }' "$WORK/ac2.out") \
    <(awk '{ print $1, $2, $NF }' "$WORK/ac2b.out") | head -4 | tr '\n' '|')"
fi

# --------------------------------- AC3/AC4 placement shift, real container runs --
# CDT-753-C1: the checker measures placement, so a region the live page moves
# must bite. Each case stages Main's two sides, patches ONE <style> rule into
# the staged live page (the reference side is staged untouched), runs both sides
# through the pinned container exactly as check.sh runs them, and compares with
# check.sh's own extracted program.
#
# Target: Main sidebar-link[0] — a region whose whole x/y/height triple PASSes
# in the AC2 run and that carries no placement-waiver entry, so a shift there is
# a FAIL, never a roster. Each patch is a transform on that one element:
# getBoundingClientRect is transform-aware (decision b) and a transform reflows
# nothing, so a case lands exactly one FAIL row and no sibling region moves.
#
# Deviation from the plan's height case, measured: the plan patches
# `main { padding-bottom: 10px }` and expects view-root[0]:height to FAIL. It
# does not — style.css:2287 (`body[data-view="board"] main { min-height: 820px }`)
# pins the live main rect at 820 px, so padding inside it grows nothing and the
# run's only FAIL is view-root[0]:padding. The case keeps the plan's intent (a
# real-container height regression on an unwaived region) on the transform target.

# One side's pinned measurement run (M4, verbatim from check.sh) plus its
# conf-rows JSON and fault channel. The lane runs one container at a time.
shift_dump() { # staged-tree out-prefix
  local tree="$1" out="$2" rc=0 fault
  docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$tree:/work:ro" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/p --window-size="1280,820" --virtual-time-budget=500 \
    --dump-dom "file:///work/index.html" >"$out.dump" 2>"$out.dump.stderr" || rc=$?
  if [ "$rc" -ne 0 ]; then
    bad AC3 "the container run for $(basename "$out") exited $rc: $(head -2 "$out.dump.stderr" | tr '\n' ' ')"
    return 1
  fi
  sed -n 's/.*<pre id="conf-rows">\([^<]*\)<\/pre>.*/\1/p' "$out.dump" | head -1 >"$out.json"
  if [ ! -s "$out.json" ]; then
    bad AC3 "the $(basename "$out") dump carries no conf-rows JSON"
    return 1
  fi
  fault=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$out.dump" | head -1)
  if [ -n "$fault" ]; then
    bad AC3 "the $(basename "$out") driver faulted: $fault"
    return 1
  fi
  return 0
}

echo "== AC3/AC4 — the pinned container measures a live placement shift as a FAIL (CDT-753-C1)"
shift_case() { # tag css token — one live-only style patch, both sides measured
  local tag="$1" css="$2" token="$3"
  local d="$WORK/shift-$tag" ltree rtree extra
  rm -rf "$d"
  rtree=$(bash "$HERE/stage.sh" ref Main "$d/ref") \
    || { bad AC3 "$tag: the reference side did not stage"; return; }
  ltree=$(bash "$HERE/stage.sh" live Main "$d/live") \
    || { bad AC3 "$tag: the live side did not stage"; return; }
  sed -e "s#</head>#<style>$css</style></head>#" "$ltree/index.html" >"$d/index.html" \
    && mv "$d/index.html" "$ltree/index.html"
  shift_dump "$rtree" "$d/ref" || return
  shift_dump "$ltree" "$d/live" || return
  if ! jq -nrc -f "$WORK/cmp.jq" --slurpfile R "$d/ref.json" --slurpfile L "$d/live.json" \
      --arg screen Main >"$d/rows.tsv"; then
    bad AC3 "$tag: the comparison program failed on the two real sides"
    return
  fi
  if awk -F'\t' -v tok="$token" '$1 == tok { f = 1; got = $NF }
      END { exit !(f && got == "FAIL") }' "$d/rows.tsv"; then
    ok AC3 "$tag lands the $token FAIL row"
  else
    bad AC3 "$tag: $token is not a FAIL row (FAIL rows: $(awk -F'\t' -v t="$token" \
      '$NF == "FAIL" && $1 != t { printf "%s ", $1 }' "$d/rows.tsv"))"
  fi
  extra=$(awk -F'\t' -v tok="$token" '$NF == "FAIL" && $1 != tok { printf "%s ", $1 }' "$d/rows.tsv")
  if [ -z "$extra" ]; then
    ok AC3 "$tag: no non-roster FAIL row beyond $token"
  else
    bad AC3 "$tag: FAIL rows beyond $token: $extra"
  fi
}

# The three tokens, one element: x, y, and height each bite on their own shift.
shift_case x '.viewnav button:first-child { transform: translateX(10px) }' \
  "sidebar-link[0]:x"
shift_case y '.viewnav button:first-child { transform: translateY(10px) }' \
  "sidebar-link[0]:y"
shift_case height '.viewnav button:first-child { transform: scaleY(1.2); transform-origin: top }' \
  "sidebar-link[0]:height"

# ------------------------------------------------- the typed Palette seam --
# CDT-753-C6-17: Palette is the one screen whose live state the harness types.
# The page's own openPalette() clears the field on open and refreshBoard()
# repaints an open palette on its cadence, so "the seam typed it once" is an
# ordering claim about who writes the field last. Both cases run the pinned
# container on the real staged live page and pin the two halves of the
# guarantee:
#   typed — the measured palette is the filtered one: one chip per ticket, and
#     every chip's own words answer the string the fixture names, with the
#     seam's confirm flag on the body.
#   blind — the seam's write is disabled in the staged copy, so the palette is
#     measured unfiltered: the run faults by name on the driver's fault channel
#     (an unmeasured state is a harness fault, never a silent row delta).
echo "== seam — the typed Palette filter is measured, and its loss faults (C6-17)"
QUERY=$(jq -r '.provenance.palette_query // ""' "$HERE/fixture.json")
seam_case() { # tag blind(0|1)
  local tag="$1" blind="$2" d ltree rc fault n chips
  d="$WORK/seam-$tag"
  rm -rf "$d"
  ltree=$(bash "$HERE/stage.sh" live Palette "$d/live") \
    || { bad seam "$tag: the live side did not stage"; return; }
  if [ "$blind" = 1 ]; then
    # Neutralise the seam's WRITE path only — cutting the whole block would cut
    # the assertion under test. The budget test is the write path's one gate, so
    # a negative budget leaves the palette unfiltered and the assertion live.
    sed -i 's/writes < WRITE_BUDGET/writes < 0/' "$ltree/fixture-view.js"
    if grep -qF 'writes < WRITE_BUDGET' "$ltree/fixture-view.js"; then
      bad seam "$tag: the staged copy still carries the seam write path"
      return
    fi
  fi
  rc=0
  docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$ltree:/work:ro" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/p --window-size="1280,820" --virtual-time-budget=500 \
    --dump-dom "file:///work/index.html" >"$d/live.dump" 2>"$d/live.dump.stderr" || rc=$?
  if [ "$rc" -ne 0 ]; then
    bad seam "$tag: the container run exited $rc: $(head -2 "$d/live.dump.stderr" | tr '\n' ' ')"
    return
  fi
  sed -n 's/.*<pre id="conf-rows">\([^<]*\)<\/pre>.*/\1/p' "$d/live.dump" | head -1 >"$d/live.json"
  fault=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$d/live.dump" | head -1)
  if [ "$blind" = 1 ]; then
    if printf '%s\n' "$fault" | grep -q 'seam:'; then
      ok seam "an unfiltered palette faults the run: $fault"
    else
      bad seam "blind: the unfiltered palette is silent (fault: '${fault:-none}')"
    fi
    return
  fi
  if [ ! -s "$d/live.json" ]; then
    bad seam "$tag: the dump carries no conf-rows JSON"
    return
  fi
  if [ -n "$fault" ]; then
    bad seam "$tag: the driver faulted: $fault"
    return
  fi
  if grep -qF 'data-palette-seam="typed"' "$d/live.dump"; then
    ok seam "the seam confirms the typed filter on the body before the read"
  else
    bad seam "$tag: body carries no data-palette-seam=\"typed\" confirm flag"
  fi
  n=$(jq -r '.roles["palette-item"] // 0' "$d/live.json")
  if [ "$n" -eq 4 ]; then
    ok seam "the measured palette lists the 4 tickets the board draws"
  else
    bad seam "$tag: palette-item measures $n, expected 4"
  fi
  chips=$(grep -o 'data-conf="palette-item">[^<]*<' "$d/live.dump" | sed 's/.*>//; s/<$//')
  if [ -z "$chips" ]; then
    bad seam "$tag: the dump carries no palette-item chip text"
    return
  fi
  if printf '%s\n' "$chips" | grep -viF -- "$QUERY" | grep -q .; then
    bad seam "$tag: a chip does not answer the typed string: $(printf '%s\n' "$chips" | grep -viF -- "$QUERY" | tr '\n' ' ')"
  else
    ok seam "every chip answers the typed string \"$QUERY\""
  fi
}
seam_case typed 0
seam_case blind 1

# Placement-row presence over the AC2 run: every screen carries the triple, and
# the totals are pinned. CDT-753-C2 measures only the active view, so the run
# matches 137 (role,i) pairs (wave 5b's Palette amend matches the fourth
# palette-item chip; wave 6b's ruling R5 matches the two journaled chat rows;
# ruling R1 matches the rail's three extra nav items; wave 6c's R2 ruling adds
# the Kanban toggle row and its five chips; wave 6d's R4 ruling adds the Console
# grouping row and its one chip; wave 6f's class C1 adds the Console disclosure
# row and its one chip):
# the placement
# triple is 411 rows (3 x 137) and the full rect set — x, y, height, width — is
# 548 (4 x 137), the four rect tokens.
echo "== AC5 — every screen carries the placement rows (CDT-753-C1)"
if awk -v screens="$SCREENS" '
    $2 ~ /\]:(x|y|height)$/ { c[$1]++; t += 1
      if ($2 ~ /:x$/) xs[$1]++; if ($2 ~ /:y$/) ys[$1]++; if ($2 ~ /:height$/) hs[$1]++ }
    END {
      n = split(screens, S, " ")
      for (i = 1; i <= n; i++) { s = S[i]
        if (xs[s] + ys[s] + hs[s] == 0) { print s " carries no x, y, or height row"; bad = 1 }
        if (c[s] % 3 != 0) { print s " carries " c[s] + 0 " placement rows, not a whole triple"; bad = 1 }
      }
      if (t != 411) { print "the run carries " t " placement rows, expected 411 (3 x 137 pairs)"; bad = 1 }
      exit bad
    }' "$WORK/ac2.out" >"$WORK/ac2.place.err"; then
  ok AC5 "all 10 screens carry x, y, and height rows for every matched pair (411 rows)"
else
  bad AC5 "placement-row presence: $(tr '\n' '|' <"$WORK/ac2.place.err")"
fi
if [ "$(awk '$2 ~ /\]:(x|y|height|width)$/' "$WORK/ac2.out" | wc -l)" -eq 548 ]; then
  ok AC5 "the run carries the 548 rect-token rows (4 per matched pair)"
else
  bad AC5 "the run carries $(awk '$2 ~ /\]:(x|y|height|width)$/' "$WORK/ac2.out" | wc -l) rect-token rows, expected 548"
fi

echo
if [ "$FAILED" -eq 0 ]; then
  echo "check-test: PASS"
  exit 0
fi
echo "check-test: FAIL — a section above failed"
exit 1
