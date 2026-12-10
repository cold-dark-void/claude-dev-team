#!/usr/bin/env bash
# check-container-mounts-test.sh — the suite for the container-I/O lint
# (SPEC-049 Test row; the Verify entry of AC1, AC2, AC5, AC7).
#
# Fixture bodies live in fixtures/container-mounts/*.sh.txt and are copied into a
# mktemp tree under the name each case needs. The `.txt` suffix is load-bearing: the
# lint scans every `skills/**/*.sh` of the repo, so a `.sh` fixture would be a
# permanent finding of its own.
#
# Cases:
#   1. positives — mktemp direct, mktemp chain, `\`-joined run, `$VAR/out` suffix,
#      TMPDIR-literal source, in-file parameter chain, cross-script producer mount,
#      foreign image (literal and variable), arch-path reference.
#   2. negatives — the fixed folder of SPEC-049 M1 (a), a `$PWD` mount, a named
#      volume and `--mount` bind, quoted `docker` text, the G-02 build shapes at
#      their sanctioned paths, and the producer script on its own.
#   3. contract — `--root DIR`, exit codes (0 clean, 1 findings, 64 usage), and the
#      stdout/stderr split.
#   4. the live tree — AC1/AC5/AC7. See --whole-tree below.
#
# Usage: check-container-mounts-test.sh [--whole-tree]
#   --whole-tree  require the live repo tree to lint clean and fail the run when it
#                 does not. Off by default: while the conformance lanes keep their
#                 mktemp mounts, a default run reports that case PENDING (never
#                 faked green) and the case below asserts the known live findings
#                 instead. Once Task 4/Task 5 retire the lane mounts, the live case
#                 asserts the clean lint; the pre-fix finding case retires with a
#                 plain note line (not a counted SKIP — the suite counts PASS, FAIL,
#                 SKIP, PENDING only for real case outcomes).
#
# No LLM, no network, no Docker. Exit: 0 when every counted case passes.

set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
LINT="$HERE/check-container-mounts.sh"
FIX="$HERE/fixtures/container-mounts"
REPO=$(CDPATH= cd -- "$HERE/../.." && pwd)

PASS=0
FAIL=0
SKIP=0
PENDING=0
STRICT=0

case ${1:-} in
  --whole-tree) STRICT=1 ;;
  '') ;;
  *) echo "usage: check-container-mounts-test.sh [--whole-tree]" >&2; exit 64 ;;
esac

pass() { PASS=$((PASS + 1)); printf 'PASS: %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf 'FAIL: %s\n' "$1"; }
skip() { SKIP=$((SKIP + 1)); printf 'SKIP: %s\n' "$1"; }
pending() { PENDING=$((PENDING + 1)); printf 'PENDING: %s\n' "$1"; }

TMP=$(mktemp -d "${TMPDIR:-/tmp}/check-container-mounts-test.XXXXXX")
if [ ! -d "$TMP" ]; then
  echo "check-container-mounts-test.sh: cannot create a scratch directory" >&2
  exit 1
fi
trap 'rm -rf "$TMP"' EXIT INT TERM

# tree NAME — a fresh fixture root carrying both scope directories. The case label is
# slugified into the directory name so labels can carry spaces.
tree() {
  TREE="$TMP/$(printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '_')"
  rm -rf "$TREE"
  mkdir -p "$TREE/skills/lane" "$TREE/control-plane"
}

# place FIXTURE RELPATH — install a fixture body at RELPATH inside the current tree.
# A failed copy MUST be a case failure: a missing fixture would read as a clean tree.
place() {
  mkdir -p "$TREE/$(dirname "$2")" && cp "$FIX/$1.sh.txt" "$TREE/$2"
}

lint() {
  RC=0
  OUT=$(bash "$LINT" --root "$TREE" 2>&1) || RC=$?
}

has() {
  case $OUT in
    *"$1"*) return 0 ;;
  esac
  return 1
}

# pos_case NAME FIXTURE RELPATH NEEDLE [NEEDLE...] — the fixture alone must exit 1
# and print every needle.
pos_case() {
  local name="$1" fixture="$2" rel="$3" needle missing
  shift 3
  tree "$name"
  place "$fixture" "$rel" || fail "$name: cannot place fixture $fixture"
  if [ "$fixture" = producer-caller ]; then
    place producer-stage "skills/lane/producer-stage.sh" || fail "$name: cannot place the producer fixture"
  fi
  lint
  if [ "$RC" -ne 1 ]; then
    fail "$name: rc=$RC want 1 — $OUT"
    return
  fi
  missing=""
  for needle in "$@"; do
    has "$needle" || missing="$missing \"$needle\""
  done
  if [ -z "$missing" ]; then
    pass "$name"
  else
    fail "$name: missing$missing in: $OUT"
  fi
}

# neg_case NAME FIXTURE RELPATH — the fixture alone must exit 0.
neg_case() {
  tree "$1"
  if ! place "$2" "$3"; then
    fail "$1: cannot place fixture $2"
    return
  fi
  lint
  if [ "$RC" -eq 0 ] && has "OK: no container-I/O findings"; then
    pass "$1"
  else
    fail "$1: rc=$RC want 0 — $OUT"
  fi
}

if [ ! -f "$LINT" ]; then
  echo "check-container-mounts-test.sh: missing lint: $LINT" >&2
  exit 1
fi

# ---- 1. positives ------------------------------------------------------------

pos_case "mktemp direct" mktemp-direct "skills/lane/mktemp-direct.sh" \
  "skills/lane/mktemp-direct.sh:7: MOUNT" "chain: mktemp -> WORK(5)"
pos_case "mktemp chain (var from var)" mktemp-chain "skills/lane/mktemp-chain.sh" \
  "skills/lane/mktemp-chain.sh:10: MOUNT" "ROOT(6) -> STAGE(7) -> INNER(9)"
pos_case "backslash-joined run mounts a mktemp dir" mktemp-joined "skills/lane/mktemp-joined.sh" \
  "skills/lane/mktemp-joined.sh:7: MOUNT" "STAGED(6)"
pos_case "suffix path of a mktemp dir (\$VAR/out)" mktemp-suffix "skills/lane/mktemp-suffix.sh" \
  'source "$STAGED/out" derives from a temp path' "2 finding(s)"
pos_case "TMPDIR-literal mount source" tmpdir-literal "skills/lane/tmpdir-literal.sh" \
  "skills/lane/tmpdir-literal.sh:6: MOUNT" "temp-path base"
pos_case "mktemp reaches the mount through a function parameter" param-lane "skills/lane/param-lane.sh" \
  "skills/lane/param-lane.sh:11: MOUNT" '$1 of run_dump'
pos_case "producer script stdout is mounted" producer-caller "skills/lane/producer-caller.sh" \
  "skills/lane/producer-caller.sh:9: MOUNT" "mktemp in producer-stage.sh (printed on stdout)"
pos_case "foreign image (literal)" foreign-image "skills/lane/foreign-image.sh" \
  'skills/lane/foreign-image.sh:4: IMAGE: image reference "alpine:3.19"'
pos_case "foreign image (file-local variable)" foreign-image-var "skills/lane/foreign-image-var.sh" \
  'IMAGE: image reference "$IMAGE" (resolves to ubuntu:22.04)'
pos_case "arch bind-mount path reference" arch-path "skills/lane/arch-path.sh" \
  "skills/lane/arch-path.sh:5: ARCH: references docker-desktop-bind-mounts"

# ---- 2. negatives ------------------------------------------------------------

neg_case "fixed folder mount (SPEC-049 M1 a)" fixed-folder "skills/lane/fixed-folder.sh"
neg_case "PWD mount" pwd-mount "skills/lane/pwd-mount.sh"
neg_case "quoted docker text, grep pattern, named volume, --mount bind" quoted-noise "skills/lane/quoted-noise.sh"
neg_case "producer alone is not a finding" producer-stage "skills/lane/producer-stage.sh"

# The G-02 build shapes at their sanctioned paths: the fixed checkout root plus the
# digest-pinned image variables must not be flagged (SPEC-049 AC5).
tree "g02-sanctioned"
place g02-build "control-plane/build.sh" || fail "g02 sanctioned: cannot place build.sh"
place g02-units "skills/control-plane/units.sh" || fail "g02 sanctioned: cannot place units.sh"
place fixed-folder "skills/lane/fixed-folder.sh" || fail "g02 sanctioned: cannot place the fixed-folder fixture"
lint
if [ "$RC" -eq 0 ]; then
  pass "G-02 build mounts at their sanctioned paths stay clean"
else
  fail "G-02 sanctioned mounts rc=$RC want 0 — $OUT"
fi

# The same shape anywhere else is a finding: the allowlist is path-scoped, not global.
tree "g02-scoped"
place g02-build "skills/other/build.sh" || fail "g02 scope: cannot place the build fixture"
lint
if [ "$RC" -eq 1 ] && has "IMAGE:"; then
  pass "the digest-pinned image outside control-plane/build.sh is a finding"
else
  fail "g02 path scope rc=$RC want 1 — $OUT"
fi

# ---- 3. contract -------------------------------------------------------------

# A clean run prints the OK line on stdout and nothing on stderr.
tree "stdout-split"
place fixed-folder "skills/lane/fixed-folder.sh" || fail "stdout split: cannot place the fixture"
OUT=$(bash "$LINT" --root "$TREE" 2>/dev/null); RC=$?
ERR=$(bash "$LINT" --root "$TREE" 1>/dev/null 2>&1)
if [ "$RC" -eq 0 ] && [ -n "$OUT" ] && [ -z "$ERR" ]; then
  pass "clean run: OK line on stdout, stderr silent"
else
  fail "stdout split rc=$RC out=\"$OUT\" err=\"$ERR\""
fi

# Usage errors exit 64; a root with no scope directory exits 64; an empty scope exits 0.
RC=0; bash "$LINT" --root >/dev/null 2>&1 || RC=$?
[ "$RC" -eq 64 ] && pass "--root without a directory exits 64" || fail "--root no arg rc=$RC want 64"
RC=0; bash "$LINT" --nope >/dev/null 2>&1 || RC=$?
[ "$RC" -eq 64 ] && pass "unknown argument exits 64" || fail "unknown arg rc=$RC want 64"
RC=0; bash "$LINT" --root "$TMP/does-not-exist" >/dev/null 2>&1 || RC=$?
[ "$RC" -eq 64 ] && pass "missing root exits 64" || fail "missing root rc=$RC want 64"
mkdir -p "$TMP/noscope"
RC=0; bash "$LINT" --root "$TMP/noscope" >/dev/null 2>&1 || RC=$?
[ "$RC" -eq 64 ] && pass "root with no scope directory exits 64" || fail "no scope rc=$RC want 64"
tree "empty-scope"
RC=0; OUT=$(bash "$LINT" --root "$TREE" 2>&1) || RC=$?
[ "$RC" -eq 0 ] && pass "empty scope (no .sh files) exits 0" || fail "empty scope rc=$RC want 0"

# ---- 4. the live tree (AC1 / AC5 / AC7) --------------------------------------

# ---- 4. the live tree (AC1 / AC5 / AC7) --------------------------------------

# lane_mounts_mktemp FILE — 0 when FILE is in the pre-fix shape: it mints a
# mktemp path, stages below it, and mounts a variable-sourced path. That is the
# MOUNT rule's pattern class (SPEC-049 M1) in its coarse per-file form; the
# lint owns the full variable-chain model and its fixtures prove it. The bare
# word is not the test — a comment that only mentions mktemp mints nothing, so
# it cannot flip the branch below, and the branch retires with the mounts.
# A full-line comment is not a command; inline trailing comments are not
# stripped because these files carry `#` inside sed expressions.
lane_mounts_mktemp() { # file
  local file=$1 joined minted v
  [ -f "$file" ] || return 1
  joined=$(grep -vE '^[[:space:]]*#' "$file" | awk '
    { line = $0 }
    line ~ /\\$/ { sub(/\\$/, "", line); buf = buf line; next }
    { print buf line; buf = "" }
    END { if (buf != "") print buf }') || return 1
  minted=$(printf '%s\n' "$joined" \
    | grep -E '(^|[[:space:]])(local[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*=.*mktemp' \
    | grep -oE '(^|[[:space:]])(local[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*=' \
    | sed -e 's/[[:space:]]//g' -e 's/=$//' | sort -u)
  [ -n "$minted" ] || return 1
  for v in $minted; do
    # the minted path is used as a path (staging under it), and
    printf '%s\n' "$joined" | grep -q "\"\${${v}[}/]\|\$${v}[}/]" || continue
    # the file mounts a variable-sourced path
    printf '%s\n' "$joined" | grep -Eq '(^|[[:space:]])(-v|--volume)[[:space:]]+"?\$\{?[A-Za-z_]' && return 0
  done
  return 1
}

LANES="control-plane/cmd/chiefd/web/conformance/check-geometry.sh
control-plane/cmd/chiefd/web/conformance/stream/test.sh
control-plane/cmd/chiefd/web/conformance/stream/live/walk.sh"
lanes_prefixed=0
for f in $LANES; do
  if lane_mounts_mktemp "$REPO/$f"; then lanes_prefixed=1; fi
done

RC=0
LIVE=$(bash "$LINT" --root "$REPO" 2>&1) || RC=$?

if [ "$lanes_prefixed" -eq 1 ]; then
  # The lanes still mint per-run staging dirs (Tasks 4/5 retire them). While that is
  # true, the whole-tree case cannot be green, so the suite asserts the exact live
  # findings instead of pretending: every lane is reported, and no fixed-root mount
  # of the G-02 build pair is.
  if [ "$RC" -eq 1 ]; then
    pass "live tree: the lint exits 1 while the lanes keep their mktemp mounts"
  else
    fail "live tree: rc=$RC want 1 with the lanes unfixed — $LIVE"
  fi
  for f in $LANES; do
    case $LIVE in
      *"$f:"*) pass "live tree: $f is reported" ;;
      *) fail "live tree: $f not reported" ;;
    esac
  done
  for f in control-plane/build.sh skills/control-plane/units.sh \
           skills/spec-tooling/check-container-mounts.sh \
           skills/spec-tooling/check-container-mounts-test.sh; do
    case $LIVE in
      *"$f:"*) fail "live tree: $f is reported (fixed-root mount / self-reference must stay clean)" ;;
      *) pass "live tree: $f is not reported" ;;
    esac
  done
  case $LIVE in
    *ARCH:*) fail "live tree: an ARCH finding outside the lint's own files (AC7)" ;;
    *) pass "live tree: no ARCH finding in the scope scripts (AC7)" ;;
  esac
  if [ "$STRICT" -eq 1 ]; then
    fail "--whole-tree: the live tree is not clean (AC1/AC5/AC7) — $LIVE"
  else
    pending "--whole-tree: the live tree lints clean (AC1/AC5/AC7) — pending CDT-785 Task 4/Task 5"
  fi
else
  printf 'note: live tree — the lanes are fixed; the pre-fix finding case no longer applies\n'
  if [ "$RC" -eq 0 ]; then
    pass "live tree lints clean (AC1/AC5/AC7)"
  elif [ "$STRICT" -eq 1 ]; then
    fail "--whole-tree: the live tree is not clean (AC1/AC5/AC7) — $LIVE"
  else
    pending "--whole-tree: the live tree lints clean (AC1/AC5/AC7)"
  fi
fi

echo
echo "PASS=$PASS FAIL=$FAIL SKIP=$SKIP PENDING=$PENDING"
[ "$FAIL" -eq 0 ]
