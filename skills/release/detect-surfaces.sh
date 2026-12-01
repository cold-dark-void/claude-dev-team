#!/usr/bin/env bash
# SPEC-041 AC8 shared Surface-detection helper: prints newly added
# user-invocable skills/<name>/SKILL.md paths, one per line. --no-renames
# throughout, so a rename onto the Surface shape counts as added; the
# --against mode also counts untracked files (git ls-files --others). A
# skill whose frontmatter carries `user-invocable: false` is internal and
# is NOT a Surface (SPEC-030 ### CDT-708 AC9). Callers: check-bump-class.sh
# and the ship-gate veto (M9). Shared — do not keep a private copy of this
# predicate (AC8).
#
# Usage:
#   detect-surfaces.sh --against REF   # worktree diff vs REF + untracked
#   detect-surfaces.sh --cached [REF]  # index vs REF (default HEAD)
#   detect-surfaces.sh --commit REV    # REV vs its parent
#
# Exit: 0 ok · 64 usage
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
set -euo pipefail

usage() {
  cat >&2 <<'EOF'
Usage: detect-surfaces.sh --against REF
       detect-surfaces.sh --cached [REF]
       detect-surfaces.sh --commit REV

Prints newly added user-invocable skills/<name>/SKILL.md paths, one per
line. A skill flagged `user-invocable: false`, any other path under skills/
(sub-docs, deeper nesting), and edits to existing skills are not a new
Surface.
EOF
}

die_usage() {
  echo "detect-surfaces.sh: $1" >&2
  usage
  exit 64
}

MODE=""
ARG=""

while [ $# -gt 0 ]; do
  case "$1" in
    --against|--cached|--commit)
      [ -z "$MODE" ] || die_usage "exactly one of --against/--cached/--commit is required"
      MODE="${1#--}"
      if [ "$MODE" = "cached" ]; then
        # REF is optional for --cached; a following non-flag word is the ref.
        if [ $# -ge 2 ] && [ -n "${2:-}" ] && [[ "$2" != --* ]]; then
          ARG="$2"
          shift
        fi
      else
        [ $# -ge 2 ] && [ -n "${2:-}" ] || die_usage "--$MODE requires a ref"
        ARG="$2"
        shift
      fi
      shift
      ;;
    -h|--help) usage; exit 64 ;;
    --*) die_usage "unknown flag: $1" ;;
    *) die_usage "unexpected argument: $1" ;;
  esac
done

[ -n "$MODE" ] || die_usage "one of --against/--cached/--commit is required"

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  die_usage "not a git repository"
fi

# True if p is a new Surface path: skills/<name>/SKILL.md (exactly one
# directory level — skills/<name>/NOTE.md and skills/<a>/<b>/SKILL.md are
# not a Surface).
is_surface_path() {
  [[ "$1" =~ ^skills/[^/]+/SKILL\.md$ ]]
}

# True if stdin carries `user-invocable: false` in the first frontmatter
# block — a flagged skill is internal, not a Surface. Same predicate shape
# as the install.sh stub generator (SPEC-030 AC12), so the two Surface
# readers agree.
is_flagged_frontmatter() {
  awk '
    NR == 1 && /^---[[:space:]]*$/ { fm = 1; next }
    fm && /^---[[:space:]]*$/ { exit }
    fm && /^user-invocable:[[:space:]]*false[[:space:]]*$/ { flag = 1; exit }
    END { exit flag ? 0 : 1 }
  '
}

case "$MODE" in
  against)
    git rev-parse --verify "$ARG" >/dev/null 2>&1 || die_usage "unresolvable ref: $ARG"
    git diff --no-renames --name-only --diff-filter=A "$ARG" -- skills/ || true
    git ls-files --others --exclude-standard -- skills/ || true
    ;;
  cached)
    REF=${ARG:-HEAD}
    git rev-parse --verify "$REF" >/dev/null 2>&1 || die_usage "unresolvable ref: $REF"
    git diff --cached --no-renames --name-only --diff-filter=A "$REF" -- skills/ || true
    ;;
  commit)
    git rev-parse --verify "${ARG}^{commit}" >/dev/null 2>&1 || die_usage "unresolvable ref: $ARG"
    if git rev-parse --verify "${ARG}^" >/dev/null 2>&1; then
      git diff-tree --no-commit-id --no-renames --name-only --diff-filter=A -r "${ARG}^" "${ARG}" -- skills/ || true
    fi
    ;;
esac | while IFS= read -r p; do
  [ -n "$p" ] || continue
  is_surface_path "$p" || continue
  # Read the frontmatter from the snapshot the mode collected from, the same
  # discipline as the version read in check-bump-class.sh: commit tree for
  # --commit, index for --cached, worktree otherwise. An unreadable file
  # carries no flag.
  case "$MODE" in
    commit) SURF_TEXT=$(git show "${ARG}:${p}" 2>/dev/null || true) ;;
    cached) SURF_TEXT=$(git show ":${p}" 2>/dev/null || true) ;;
    *) SURF_TEXT=$(cat -- "$p" 2>/dev/null || true) ;;
  esac
  if printf '%s\n' "$SURF_TEXT" | is_flagged_frontmatter; then
    continue
  fi
  printf '%s\n' "$p"
done
