#!/usr/bin/env bash
# tests/lib/hermetic.sh — SPEC-030 R20 hermetic suite helper. Source-only.
#
#   hermetic_init     Creates one mktemp -d root under the caller's TMPDIR
#                     (default /tmp), exports HERMETIC_ROOT (that root),
#                     TMPDIR=$HERMETIC_ROOT/tmp and HOME=$HERMETIC_ROOT/home
#                     (both created), unsets XDG_CONFIG_HOME and
#                     SHIP_START_SHA, ceilings git
#                     directory discovery at HERMETIC_ROOT
#                     (GIT_CEILING_DIRECTORIES), exports fixed
#                     GIT_AUTHOR_NAME/GIT_AUTHOR_EMAIL/GIT_COMMITTER_NAME/
#                     GIT_COMMITTER_EMAIL values, and installs
#                     `trap hermetic_cleanup EXIT`.
#   hermetic_cleanup  rm -rf "$HERMETIC_ROOT" (no-op if unset).
#   write_changelog_section
#                     write_changelog_section <repo> <ver> <lead> [detail]
#                     Writes CHANGELOG.md with one ### v<ver> lead bullet.
#                     Default detail is "detail text" (ship-history fixtures).
#                     Pass "fixture" as detail to match ship-steps bytes.
#
# A suite that installs its own EXIT trap after hermetic_init MUST call
# hermetic_cleanup from that trap.

hermetic_init() {
  # pwd -P: macOS runners export TMPDIR with a trailing slash (and /var as a
  # symlink of /private/var), so the raw mktemp template carries a doubled
  # slash that survives into every path built from HERMETIC_ROOT — while the
  # engine normalizes via cd/pwd when it computes paths (report-path reserve),
  # and any WANT string the suite concatenates from $HERMETIC_ROOT/$TMP then
  # disagrees with the got path char-for-char (v2.9.0 macos lane). Canonicalize
  # once, here, so both sides of every compare share one spelling.
  HERMETIC_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/hermetic.XXXXXX")
  HERMETIC_ROOT=$(cd "$HERMETIC_ROOT" && pwd -P)
  export HERMETIC_ROOT
  export TMPDIR="$HERMETIC_ROOT/tmp"
  export HOME="$HERMETIC_ROOT/home"
  mkdir -p "$TMPDIR" "$HOME"
  # Ceiling git discovery at the hermetic root (CDT-534 Q6): under the
  # parallel runner the worker TMPDIR nests inside the worker clone, so
  # "not a repo" fixtures would otherwise ascend into the worker repo.
  # Fixtures that git-init themselves are still found: the ceiling sits
  # above them.
  export GIT_CEILING_DIRECTORIES="$HERMETIC_ROOT"
  unset XDG_CONFIG_HOME
  # A release session exports SHIP_START_SHA; the parallel pool forwards it, so
  # clear it here or ship-start.sh default mode fails (exit 64) in fixtures.
  unset SHIP_START_SHA
  export GIT_AUTHOR_NAME="hermetic"
  export GIT_AUTHOR_EMAIL="hermetic@example.invalid"
  export GIT_COMMITTER_NAME="hermetic"
  export GIT_COMMITTER_EMAIL="hermetic@example.invalid"
  trap hermetic_cleanup EXIT
}

hermetic_cleanup() {
  [ -n "${HERMETIC_ROOT:-}" ] && rm -rf "$HERMETIC_ROOT"
  return 0
}

write_changelog_section() {
  # write_changelog_section <repo> <ver> <lead> [detail]
  local d="$1" ver="$2" lead="$3" detail="${4:-detail text}"
  cat >"$d/CHANGELOG.md" <<EOF || return 1
# Changelog

### v${ver}
- **${lead}** — ${detail}
EOF
}
