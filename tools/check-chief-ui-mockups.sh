#!/usr/bin/env bash
# check-chief-ui-mockups.sh — Chief UI mockup immutability guard (CDT-763-C1).
#
#   bash tools/check-chief-ui-mockups.sh [--root DIR]
#
# The Chief UI boards under docs/mockups/chief-ui-canvas/ are the design source
# of truth the conformance checker measures against (SPEC-048). A ticket must
# not edit them. They change only by operator ruling, logged in
# docs/internal/chief-ui-acceptance.md ("Mockup immutability rule — CDT-763")
# with a matching entry in the exemption table below.
#
# Checks (each is named in every failure line):
#   pin               the pinned baseline commit exists
#   identity          every changed file in the scope carries a ruling
#   stale-exemption   every ruling entry matches a changed file
#   reference-check   reference/generate.sh --check reproduces the pages
#
# Rulings come from two places:
#   1. The exemption table in this file. One ruling per line, fields split by a
#      tab, path relative to the repo root:
#        exempt: <path>\t<ruling-ref>
#      (the indented form is documentation; only an unindented line is an entry)
#   2. MOCKUPS_GUARD_EXTRA_EXEMPT — colon-separated paths, no ruling ref.
#      Both sources are validated in both directions: an unruled change fails
#      the identity check and a ruling with no change fails the stale check.
#
# CDT-763-C12 ruling R1 (epic CDT-763, 2026-12-07): the reference pages carry
# the C5-C11 content roles — generate.sh's role table is the single vocabulary
# owner, so the generated pages and the generator move together. The boards
# themselves (.dc.html) stay byte-identical to the pin; the reference pages
# are the generated, linguist-generated pair (SPEC-048 M6).
#
# Docker-free: bash, git, awk.
#
# Exit: 0 clean; 1 with one line per failing check; 64 usage.
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
set -uo pipefail

PROG="check-chief-ui-mockups.sh"
PIN="838b041"
SCOPE="docs/mockups/chief-ui-canvas"

usage() {
  cat >&2 <<'EOF'
Usage: bash tools/check-chief-ui-mockups.sh [--root DIR]

Refuses (exit 1) any change under docs/mockups/chief-ui-canvas/ against the
pinned baseline commit that does not carry an operator ruling: a ruling is an
`# exempt: <path>\t<ruling-ref>` line in this file, or a colon-separated path
in $MOCKUPS_GUARD_EXTRA_EXEMPT. A ruling that matches no change is stale and
also fails. Re-runs reference/generate.sh --check.

Exit 0 clean; 1 named failing check(s); 64 usage.
EOF
}

ROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
# exempt: docs/mockups/chief-ui-canvas/reference/generate.sh	CDT-763-C12 R1 (2026-12-07): the C5-C11 content roles join the role table
# exempt: docs/mockups/chief-ui-canvas/reference/Calm.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
# exempt: docs/mockups/chief-ui-canvas/reference/Console.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
# exempt: docs/mockups/chief-ui-canvas/reference/Kanban.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
# exempt: docs/mockups/chief-ui-canvas/reference/Main.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
# exempt: docs/mockups/chief-ui-canvas/reference/Mobile.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
# exempt: docs/mockups/chief-ui-canvas/reference/RunDetail.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
# exempt: docs/mockups/chief-ui-canvas/reference/Timeline.html	CDT-763-C12 R1 (2026-12-07): regenerated with the C5-C11 content roles
while [ $# -gt 0 ]; do
  case $1 in
    --root)
      [ -n "${2:-}" ] || { usage; exit 64; }
      ROOT=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 64
      ;;
    *)
      echo "$PROG: unknown argument $1" >&2
      usage
      exit 64
      ;;
  esac
done
[ -d "$ROOT" ] || { echo "$PROG: no such directory $ROOT" >&2; usage; exit 64; }
git -C "$ROOT" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
  || { echo "$PROG: $ROOT is not a git work tree" >&2; exit 64; }

SCRIPT_FILE=${BASH_SOURCE[0]}
failures=""
name_fail() { # name_fail <check> — record a failing check name
  case $failures in
    *" $1 "*) ;;
    *) failures="$failures $1 "
  esac
}

# --- check: pin -------------------------------------------------------------
# The pin is a precondition: identity and staleness cannot be measured against
# a baseline that is not in this repository.
if ! git -C "$ROOT" cat-file -e "${PIN}^{commit}" 2>/dev/null; then
  printf 'FAIL: pin — pinned baseline commit %s is not in this repository\n' "$PIN" >&2
  echo "$PROG: refuse — 1 failing check: pin" >&2
  exit 1
fi
PIN_SHA=$(git -C "$ROOT" rev-parse --short "$PIN^{commit}")

# --- the changed set --------------------------------------------------------
changed=$(mktemp "${TMPDIR:-/tmp}/chief-ui-changed.XXXXXX")
ruled=$(mktemp "${TMPDIR:-/tmp}/chief-ui-ruled.XXXXXX")
trap 'rm -f "$changed" "$ruled"' EXIT
{
  git -C "$ROOT" diff --name-only "${PIN}^{commit}" -- "$SCOPE"
  git -C "$ROOT" ls-files --others --exclude-standard -- "$SCOPE"
} | sort -u > "$changed"

# --- the ruling set ---------------------------------------------------------
# Table entries print "<path>\t<ruling-ref>"; a malformed line prints
# "MALFORMED\t<line>". $MOCKUPS_GUARD_EXTRA_EXEMPT entries carry the ref (env).
# Parsing is strict to the documented contract: exactly two tab-separated
# fields. Any other shape (no tab, extra tab, empty field) is malformed.
{
  [ -f "$SCRIPT_FILE" ] \
    && awk '
      /^# exempt:/ {
        line = substr($0, 10)
        sub(/^[ \t]+/, "", line)
        n = split(line, f, "\t")
        if (n != 2 || f[1] == "" || f[2] == "") { printf "MALFORMED\t%s\n", line; next }
        printf "%s\t%s\n", f[1], f[2]
      }' "$SCRIPT_FILE"
  if [ -n "${MOCKUPS_GUARD_EXTRA_EXEMPT:-}" ]; then
    printf '%s\n' "${MOCKUPS_GUARD_EXTRA_EXEMPT}" | tr ':' '\n' | while IFS= read -r p; do
      [ -n "$p" ] && printf '%s\t(env)\n' "$p"
    done
  fi
} > "$ruled"

# --- check: identity --------------------------------------------------------
# The ruled paths are captured once, then matched from the variable: cut piped
# into a -q grep dies of SIGPIPE when grep exits at its first match (the
# v2.10.18 stale-table-ruling flake, CDT-894 AC3).
ruled_paths=$(cut -f1 "$ruled")
unruled=""
unruled_count=0
while IFS= read -r path; do
  [ -n "$path" ] || continue
  if ! grep -qxF "$path" <<< "$ruled_paths"; then
    unruled="$unruled  $path\n"
    unruled_count=$((unruled_count + 1))
  fi
done < "$changed"
if grep -qx 'MALFORMED' <<< "$ruled_paths"; then
  printf 'FAIL: identity — malformed exemption line(s) in %s (need <path> TAB <ruling-ref>):\n%b\n' \
    "$SCRIPT_FILE" \
    "$(awk -F'\t' '$1 == "MALFORMED" { printf "  %s", $2; for (i = 3; i <= NF; i++) printf "\t%s", $i; printf "\n" }' "$ruled")" >&2
  name_fail identity
fi
if [ "$unruled_count" -gt 0 ]; then
  printf 'FAIL: identity — %s change(s) under %s with no operator ruling:\n' \
    "$unruled_count" "$SCOPE" >&2
  printf '%b' "$unruled" >&2
  name_fail identity
fi

# --- check: stale-exemption -------------------------------------------------
stale=""
stale_count=0
while IFS=$'\t' read -r path ref; do
  [ -n "$path" ] || continue
  [ "$path" = "MALFORMED" ] && continue
  if ! grep -qxF "$path" "$changed"; then
    stale="$stale  $path ($ref)\n"
    stale_count=$((stale_count + 1))
  fi
done < "$ruled"
if [ "$stale_count" -gt 0 ]; then
  printf 'FAIL: stale-exemption — %s ruling(s) match no change under %s:\n' \
    "$stale_count" "$SCOPE" >&2
  printf '%b' "$stale" >&2
  name_fail stale-exemption
fi

# --- check: reference-check -------------------------------------------------
GEN="$ROOT/$SCOPE/reference/generate.sh"
gen_out=""
if [ ! -f "$GEN" ]; then
  printf 'FAIL: reference-check — %s is missing\n' "$SCOPE/reference/generate.sh" >&2
  name_fail reference-check
else
  gen_out=$(cd "$ROOT" && sh "$GEN" --check 2>&1)
  gen_rc=$?
  if [ "$gen_rc" -ne 0 ]; then
    printf 'FAIL: reference-check — generate.sh --check exited %s:\n' "$gen_rc" >&2
    printf '%s\n' "$gen_out" >&2
    name_fail reference-check
  fi
fi

# --- verdict ----------------------------------------------------------------
if [ -n "$failures" ]; then
  printf '%s: refuse — %s failing check(s):%s\n' "$PROG" \
    "$(printf '%s\n' "$failures" | wc -w | tr -d ' ')" "${failures}" >&2
  exit 1
fi

printf '%s: ok — %s clean (%s change(s), %s ruling(s)), reference check: %s\n' \
  "$PROG" "$SCOPE" "$(grep -c . "$changed" || true)" "$(grep -c . "$ruled" || true)" \
  "$(printf '%s\n' "$gen_out" | tail -1)"
exit 0
