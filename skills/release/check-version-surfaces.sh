#!/usr/bin/env bash
# SPEC-010 CDT-827 version-surface consistency gate: every version surface CI
# checks MUST carry one version. The surfaces are the newest `### vX.Y.Z`
# heading in CHANGELOG.md, the `.claude-plugin/plugin.json` `"version"` field,
# and the root `package.json` `"version"` field (the DSH bundle manifest).
#
# Release v2.9.36 bumped the pair and left package.json stale, so CI failed on
# dsh/dsh-test.sh's `bundle version matches .claude-plugin/plugin.json` — the
# mismatch reached the tag and the push because no release gate mirrored the CI
# assertion. This gate is that mirror, run pre-commit (SKILL.md Step 4.15).
# dsh/dsh-test.sh stays the CI backstop and is unchanged.
#
# Deliberately node-free: dsh/dsh-test.sh requires node and skips (exit 77)
# without it, which would gate a release step fail-open. bash + sed only.
#
# Read-only by design: the gate inspects and reports; it mutates no index, no
# ref, and no file, so there is no check-then-act window between the read and
# the verdict.
#
# Usage:
#   check-version-surfaces.sh          # run at the repo root of the release
#
# Exit: 0 all three surfaces agree (a leading `v` on the changelog heading is
#   the only allowed difference) · 1 on a mismatch, or a missing/unparseable
#   version on any surface (fail-closed) · 64 usage
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
set -euo pipefail
export LC_ALL=C

GATE="check-version-surfaces.sh"
CHANGELOG="CHANGELOG.md"
PLUGIN_JSON=".claude-plugin/plugin.json"
PACKAGE_JSON="package.json"

usage() {
  cat >&2 <<'EOF'
Usage: check-version-surfaces.sh

Reads the three version surfaces from the repo root of the current worktree:
the newest `### vX.Y.Z` heading in CHANGELOG.md, the "version" field of
.claude-plugin/plugin.json, and the "version" field of the root package.json.

Passes (exit 0) when all three carry the same version — a leading `v` on the
changelog heading is the only allowed difference.

Refuses (exit 1) on a mismatch, or when any surface is missing, unreadable,
or holds an unparseable version (fail-closed).

Exit 0 ok; 1 version-surface drift; 64 usage. Does not mutate the index, the
worktree, or any ref.
EOF
}

if [ $# -gt 0 ]; then
  case "$1" in
    -h|--help) usage; exit 64 ;;
    --*) echo "$GATE: unknown flag: $1" >&2; usage; exit 64 ;;
    *) echo "$GATE: unexpected argument: $1" >&2; usage; exit 64 ;;
  esac
fi

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "$GATE: not a git repository" >&2
  exit 64
fi

ROOT=$(git rev-parse --show-toplevel)
cd "$ROOT"

# --- readers ---------------------------------------------------------------
is_version() { # bare or v-prefixed semver core, optional -pre / +build suffix
  [[ "$1" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]*)?(\+[0-9A-Za-z][0-9A-Za-z.-]*)?$ ]]
}

changelog_ver() { # newest `### <version>` heading token (first heading wins)
  # Quit after the first heading: `sed … | head -1` on the real CHANGELOG.md
  # (2993 lines, 643 headings) makes sed outlive head, so sed dies of SIGPIPE
  # (exit 141) and `set -o pipefail` turns that into a failed read → the
  # changelog surface reads as missing on a consistent tree. Early quit keeps
  # the reader self-contained: at most one line out, exit 0.
  # Close the brace block with `;}` — BSD sed (the macOS lane) requires the
  # semicolon before `}` and exits 1 on `q}`; GNU sed accepts both.
  sed -n '/^###[[:space:]]/{s/^###[[:space:]]\{1,\}\([^[:space:]]\{1,\}\).*/\1/p;q;}' "$1"
}

json_ver() { # top-level "version" value of a 2-space-indented JSON document
  # Same early-quit shape as changelog_ver() — same SIGPIPE-vs-head race, and
  # the same BSD-safe `;}` brace close.
  sed -n '/^  "version"[[:space:]]*:[[:space:]]*"/{s/^  "version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p;q;}' "$1"
}

# read_surface <path> <reader> — sets SURFACE_RAW / SURFACE_STATE /
# SURFACE_NORM. State is ok, missing (absent/unreadable/empty value), or
# unparseable (present, not a version). SURFACE_NORM is the value with a
# leading `v` stripped — the only difference the gate tolerates.
SURFACE_RAW=""
SURFACE_STATE=""
SURFACE_NORM=""
read_surface() {
  local path="$1" reader="$2" raw=""
  SURFACE_RAW=""
  SURFACE_STATE=""
  SURFACE_NORM=""
  if [ ! -f "$path" ]; then
    SURFACE_STATE="missing"
    return 0
  fi
  # No `| head -1` here: the readers quit after their first match, so the
  # capture is already one line, and a downstream head would race the reader
  # into a SIGPIPE exit that `|| raw=""` silently reports as a missing surface.
  raw=$("$reader" "$path" 2>/dev/null) || raw=""
  if [ -z "$raw" ]; then
    SURFACE_STATE="missing"
    return 0
  fi
  SURFACE_RAW="$raw"
  if ! is_version "$raw"; then
    SURFACE_STATE="unparseable"
    return 0
  fi
  SURFACE_STATE="ok"
  SURFACE_NORM="${raw#v}"
}

read_surface "$CHANGELOG" changelog_ver
CL_RAW="$SURFACE_RAW"; CL_STATE="$SURFACE_STATE"; CL="$SURFACE_NORM"
read_surface "$PLUGIN_JSON" json_ver
PJ_RAW="$SURFACE_RAW"; PJ_STATE="$SURFACE_STATE"; PJ="$SURFACE_NORM"
read_surface "$PACKAGE_JSON" json_ver
PM_RAW="$SURFACE_RAW"; PM_STATE="$SURFACE_STATE"; PM="$SURFACE_NORM"

label_of() { # <state> <raw> <label-index> → display value for a surface
  case "$1" in
    ok) printf '%s' "$2" ;;
    missing) printf '<no version in %s>' "$3" ;;
    *) printf '<unparseable version in %s: %s>' "$3" "$2" ;;
  esac
}

CL_LABEL=$(label_of "$CL_STATE" "$CL_RAW" "$CHANGELOG")
PJ_LABEL=$(label_of "$PJ_STATE" "$PJ_RAW" "$PLUGIN_JSON")
PM_LABEL=$(label_of "$PM_STATE" "$PM_RAW" "$PACKAGE_JSON")

report_surfaces() {
  printf '  %s: %s\n' "$CHANGELOG" "$CL_LABEL"
  printf '  %s: %s\n' "$PLUGIN_JSON" "$PJ_LABEL"
  printf '  %s: %s\n' "$PACKAGE_JSON" "$PM_LABEL"
}

HALT_LINE="  MUST NOT commit/tag/push until every version surface carries one version"

# --- fail-closed on an unreadable surface ----------------------------------
if [ "$CL_STATE" != "ok" ] || [ "$PJ_STATE" != "ok" ] || [ "$PM_STATE" != "ok" ]; then
  {
    echo "version-surfaces: $GATE refuses — a version surface is missing or unparseable (fail-closed)"
    report_surfaces
    echo "  every surface must hold one readable semver version (SPEC-010 CDT-827)"
    echo "$HALT_LINE"
  } >&2
  exit 1
fi

# --- agree / drift ---------------------------------------------------------
if [ "$CL" = "$PJ" ] && [ "$PJ" = "$PM" ]; then
  echo "version-surfaces: ok — $CHANGELOG, $PLUGIN_JSON, $PACKAGE_JSON all carry $CL"
  exit 0
fi

# Name the surface(s) that differ from the value at least two surfaces carry.
# With no such majority value (all three distinct), every surface is named.
MAJORITY=""
if [ "$CL" = "$PJ" ] || [ "$CL" = "$PM" ]; then
  MAJORITY="$CL"
elif [ "$PJ" = "$PM" ]; then
  MAJORITY="$PJ"
fi

bad=""
if [ -z "$MAJORITY" ]; then
  bad=" $CHANGELOG $PLUGIN_JSON $PACKAGE_JSON (no two agree)"
else
  if [ "$CL" != "$MAJORITY" ]; then bad="$bad $CHANGELOG"; fi
  if [ "$PJ" != "$MAJORITY" ]; then bad="$bad $PLUGIN_JSON"; fi
  if [ "$PM" != "$MAJORITY" ]; then bad="$bad $PACKAGE_JSON"; fi
fi

{
  echo "version-surfaces: $GATE refuses — the version surfaces do not agree"
  report_surfaces
  echo "  mismatched surface(s):$bad"
  echo "  one declared version drives all three surfaces (SPEC-010 CDT-827); the changelog heading's leading v is the only allowed difference"
  echo "$HALT_LINE"
} >&2
exit 1
