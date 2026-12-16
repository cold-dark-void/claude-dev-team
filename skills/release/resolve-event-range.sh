#!/usr/bin/env bash
# SPEC-053 AC3: resolve the commit range the bump-class gate runs over from a
# GitHub event payload. Pure subprocess — no LLM, no network, no mutation.
#
# Usage (env-driven, the same variables the CI step passes):
#   EVENT_NAME     github.event_name (push, pull_request, workflow_dispatch, …)
#   PR_BASE        github.event.pull_request.base.sha
#   PR_HEAD        github.event.pull_request.head.sha
#   PUSH_BEFORE    github.event.before
#   PUSH_AFTER     github.event.after
#
# stdout: BASE..TIP — the range to check. Empty stdout means there is nothing
#         valid to check: the caller skips, and a ::notice:: on stderr says why.
# Exit: 0 resolvable range or documented skip · 64 usage.
#
# The dispatch path is the reason this script exists: a workflow_dispatch event
# carries no before/after SHAs, so the range built from the payload alone
# degenerated to "^.." and check-bump-class.sh exited 64 (SPEC-053 Failure 2).
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
set -uo pipefail

usage() {
  cat >&2 <<'EOF'
Usage: EVENT_NAME=NAME [PR_BASE=SHA PR_HEAD=SHA PUSH_BEFORE=SHA PUSH_AFTER=SHA] \
       bash resolve-event-range.sh

Prints the BASE..TIP range for the bump-class gate on stdout. Empty stdout is
a skip: the event has no range and HEAD has no parent to check. Notices and
warnings go to stderr as GitHub Actions annotations.

Exit 0 range printed or documented skip; 64 usage.
EOF
}

case "${1:-}" in
  -h|--help) usage; exit 64 ;;
  "") : ;;
  *) echo "resolve-event-range.sh: unexpected argument: $1" >&2; usage; exit 64 ;;
esac

EVENT_NAME="${EVENT_NAME:-}"
PR_BASE="${PR_BASE:-}"
PR_HEAD="${PR_HEAD:-}"
PUSH_BEFORE="${PUSH_BEFORE:-}"
PUSH_AFTER="${PUSH_AFTER:-}"

if [ "$EVENT_NAME" = "pull_request" ]; then
  printf '%s..%s\n' "$PR_BASE" "$PR_HEAD"
  exit 0
fi

if [ -z "$PUSH_BEFORE" ] && [ -z "$PUSH_AFTER" ]; then
  # workflow_dispatch (and any other event with no SHAs, CDT-844): keep the
  # gate live on the tip commit instead of handing the checker a broken range.
  if git rev-parse --verify --quiet 'HEAD^' >/dev/null 2>&1; then
    echo "::notice::no event range for event_name=$EVENT_NAME — checking the tip commit HEAD^..HEAD" >&2
    printf 'HEAD^..HEAD\n'
  else
    echo "::notice::no event range for event_name=$EVENT_NAME and HEAD has no parent — skipping the range check" >&2
  fi
  exit 0
fi

if printf '%s' "$PUSH_BEFORE" | grep -qE '^0+$'; then
  printf 'origin/master..%s\n' "$PUSH_AFTER"
elif git cat-file -e "$PUSH_BEFORE^{commit}" 2>/dev/null; then
  printf '%s..%s\n' "$PUSH_BEFORE" "$PUSH_AFTER"
else
  echo "::warning::before=$PUSH_BEFORE is not in history (force push); checking $PUSH_AFTER only" >&2
  printf '%s^..%s\n' "$PUSH_AFTER" "$PUSH_AFTER"
fi
