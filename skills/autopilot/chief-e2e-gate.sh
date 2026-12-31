#!/usr/bin/env bash
# CDT-960 / SPEC-075 AC7: require a final-HEAD served-page pass for web diffs.
# Subprocess CLI; never sourced. Exit 0 skips or passes, exit 1 halts BC7.
set -uo pipefail

if [ "$#" -ne 0 ]; then
  echo "usage: chief-e2e-gate.sh" >&2
  exit 64
fi

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd) || exit 64
halt() {
  printf 'HALT BC7 chief-e2e test-chief-e2e.sh: %s\n' "$1" >&2
  exit 1
}

RANGE=$(bash "$SCRIPT_DIR/merge-base-range.sh" 2>/dev/null) || \
  halt "cannot resolve merge-base range for control-plane/cmd/chiefd/web/"
MERGE_BASE=$(printf '%s\n' "$RANGE" | sed -n 's/^MERGE_BASE=//p')
[ -n "$MERGE_BASE" ] || halt "merge-base range has no MERGE_BASE"

# DRIVER-RULING-960-SHIP-1 item 4: the known-fail register is temporary for
# CDT-959. A ticket named in the register cannot ship until every entry that
# names it is gone and the suite passes with zero known-fails.
BRANCH=$(git rev-parse --abbrev-ref HEAD 2>/dev/null) || BRANCH=""
SHIPPED_TICKET=$(printf '%s' "$BRANCH" | grep -oE '[Cc][Dd][Tt]-[0-9]+' | head -1 | tr '[:lower:]' '[:upper:]')
REPO_ROOT=$(git rev-parse --show-toplevel 2>/dev/null) || REPO_ROOT=""
REGISTER="$REPO_ROOT/control-plane/cmd/chiefd/web/test-chief-e2e-known-fail.json"
if [ -n "$SHIPPED_TICKET" ] && [ -f "$REGISTER" ]; then
  if jq -e --arg ticket "$SHIPPED_TICKET" 'any(.[]; (.ticket // "") == $ticket)' "$REGISTER" >/dev/null 2>&1; then
    halt "known-fail register names the shipped ticket $SHIPPED_TICKET"
  fi
fi

TOUCHED=$(git diff --name-only "$MERGE_BASE"..HEAD -- control-plane/cmd/chiefd/web/) || \
  halt "cannot inspect control-plane/cmd/chiefd/web/ diff"
[ -n "$TOUCHED" ] || {
  printf '%s\n' 'SKIP chief-e2e: control-plane/cmd/chiefd/web/ unchanged'
  exit 0
}

HEAD=$(git rev-parse HEAD) || halt "cannot resolve HEAD"
GIT_DIR=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null) || GIT_DIR=""
RECORD=${CHIEF_E2E_PASS_RECORD:-$GIT_DIR/chief-e2e-pass.json}
[ -n "$RECORD" ] && [ -f "$RECORD" ] || halt "missing pass record $RECORD"
jq -e . "$RECORD" >/dev/null 2>&1 || halt "invalid pass record $RECORD"
RECORD_COMMIT=$(jq -r '.commit // ""' "$RECORD")
[ "$RECORD_COMMIT" = "$HEAD" ] || \
  halt "stale pass record commit $RECORD_COMMIT, HEAD is $HEAD"
[ "$(jq -r '.result // ""' "$RECORD")" = "PASS" ] || halt "pass record result is not PASS"
[ "$(jq -r '.tree_clean // false' "$RECORD")" = "true" ] || \
  halt "pass record does not attest a clean tree"
[ -z "$(git status --porcelain)" ] || halt "invoking tree is dirty"

COMMAND=$(jq -r '.command // ""' "$RECORD")
case "$COMMAND" in
  *test-chief-e2e.sh*) ;;
  *) halt "pass record does not cite test-chief-e2e.sh" ;;
esac
CASES=$(jq -r '.cases // 0' "$RECORD")
case "$CASES" in
  ''|*[!0-9]*) halt "pass record has a non-numeric case count" ;;
esac
[ "$CASES" -gt 0 ] || halt "pass record has no passing cases"
printf 'PASS chief-e2e: command=%s result=PASS commit=%s cases=%s\n' \
  "$COMMAND" "$HEAD" "$CASES"
exit 0
