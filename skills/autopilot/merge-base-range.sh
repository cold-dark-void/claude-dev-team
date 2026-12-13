#!/usr/bin/env bash
#
# autopilot/merge-base-range.sh — the one implementation of SPEC-033 N3a's
# `origin/HEAD` merge-base probe (CDT-818 rework, TL review).
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Usage:
#   merge-base-range.sh
#
# Resolves the graded diff range the ship-gate council pass uses twice:
# §3a (the M14(e) council tier grade) and §4c (the CDT-818 deferred-claim
# audit). SPEC-021 C1 makes every fenced block a separate shell, so each fence
# re-resolves the range by calling this script — a shared implementation, not a
# second default-branch resolution path (SPEC-033 M14(e) forbids a second one).
#
# Resolution order, unchanged from the probe it replaces:
#   git symbolic-ref refs/remotes/origin/HEAD  ->  refs/remotes/origin/<branch>
#   strip the "refs/remotes/" prefix           ->  DEFAULT=origin/<branch>
#   git merge-base "$DEFAULT" HEAD             ->  MERGE_BASE=<sha>
#
# Output (stdout, one KEY=value line per value, printed only when both steps
# succeeded — never a partial range):
#   DEFAULT=origin/<default-branch>
#   MERGE_BASE=<commit sha>
#
# The caller consumes it with a quoted extraction, never `eval`:
#   RANGE=$(skills/autopilot/merge-base-range.sh) || RANGE=""
#   MERGE_BASE=$(printf '%s\n' "$RANGE" | sed -n 's/^MERGE_BASE=//p')
#
# Exit codes:
#   0   both values printed
#  64   usage error (wrong argc)
#  65   the probe failed — `origin/HEAD` does not resolve, or `git merge-base`
#       failed. The cause goes to stderr and stdout stays empty.
#
# The caller owns the consequence of exit 65; they differ by section and are
# NOT interchangeable: §3a grades the council tier to `full`
# (`fail-closed: <cause>`), §4c records `UNVERIFIED` for every deferred claim.

set -euo pipefail

USAGE='Usage: merge-base-range.sh'

if [ $# -ne 0 ]; then
  printf '%s\n' "$USAGE" >&2
  exit 64
fi

if ! DEFAULT_REF=$(git symbolic-ref refs/remotes/origin/HEAD); then
  printf '%s\n' 'merge-base-range.sh: refs/remotes/origin/HEAD does not resolve' >&2 \
    || exit 65
  exit 65
fi
DEFAULT="${DEFAULT_REF#refs/remotes/}"

if ! MERGE_BASE=$(git merge-base "$DEFAULT" HEAD); then
  printf '%s\n' "merge-base-range.sh: git merge-base $DEFAULT HEAD failed" >&2 || exit 65
  exit 65
fi

printf 'DEFAULT=%s\n' "$DEFAULT" || exit 65
printf 'MERGE_BASE=%s\n' "$MERGE_BASE" || exit 65
exit 0
