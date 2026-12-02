#!/usr/bin/env bash
# SPEC-010 CDT-692 control-plane VERSION gate: a release that changes
# control-plane/ code MUST carry a strictly greater control-plane/VERSION.
# The service directory owns its own version (control-plane/VERSION, never
# .claude-plugin/plugin.json), so a service change folded into a plugin
# release could ship with the service version left stale.
#
# The change set is the /release Step 1/2 window: every tracked-or-staged
# path whose content differs between REF and the current worktree/index
# state (git diff REF + git diff --cached REF). Untracked files are not
# tracked-or-staged, so they are not in the set.
#
# Read-only by design: the gate inspects and reports, it never acts on the
# repository (no index, no ref, no file writes), so there is no check-then-act
# window between the change set and the verdict.
#
# Usage:
#   check-control-plane-version.sh                # change set vs HEAD
#   check-control-plane-version.sh --against REF  # same window from REF
#
# Exit: 0 ok · 1 VERSION not bumped (fail-closed on a missing/unparseable
#   VERSION while control-plane/ code changed) · 64 usage
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
set -euo pipefail
export LC_ALL=C

GATE="check-control-plane-version.sh"
CP_DIR="control-plane/"
CP_VERSION="control-plane/VERSION"

usage() {
  cat >&2 <<'EOF'
Usage: check-control-plane-version.sh [--against REF]

REF defaults to HEAD. The change set is every tracked-or-staged path that
differs between REF and the worktree/index state.

Passes (exit 0) when no control-plane/ path changed, when the only changed
control-plane/ path is control-plane/VERSION (a service-only release), or when
control-plane/ code changed and the worktree control-plane/VERSION is strictly
greater than the value at REF.

Refuses (exit 1) when control-plane/ code changed with an equal, lower,
missing, or unparseable control-plane/VERSION.

Exit 0 ok; 1 version gate violation; 64 usage. Does not mutate the index,
the worktree, or any ref.
EOF
}

REF=""
has_against=0

while [ $# -gt 0 ]; do
  case "$1" in
    --against)
      [ $# -ge 2 ] && [ -n "${2:-}" ] || { echo "$GATE: --against requires a ref" >&2; usage; exit 64; }
      REF="$2"
      has_against=1
      shift 2
      ;;
    -h|--help) usage; exit 64 ;;
    --*)
      echo "$GATE: unknown flag: $1" >&2
      usage
      exit 64
      ;;
    *)
      echo "$GATE: unexpected argument: $1" >&2
      usage
      exit 64
      ;;
  esac
done

[ "$has_against" -eq 1 ] || REF="HEAD"

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "$GATE: not a git repository" >&2
  exit 64
fi

if ! REF_SHA=$(git rev-parse --verify -q "${REF}^{commit}" 2>/dev/null); then
  echo "$GATE: unresolvable ref: $REF" >&2
  exit 64
fi

ROOT=$(git rev-parse --show-toplevel)
cd "$ROOT"

# --- change set ------------------------------------------------------------
changed=$(
  {
    git diff --no-renames --name-only "$REF_SHA" -- . 2>/dev/null || true
    git diff --cached --no-renames --name-only "$REF_SHA" -- . 2>/dev/null || true
  } | sort -u
)
cp_changed=$(printf '%s\n' "$changed" | grep "^$CP_DIR" || true)
cp_code=$(printf '%s\n' "$cp_changed" | grep -vx "$CP_VERSION" || true)

if [ -z "$cp_changed" ]; then
  echo "cp-version: no control-plane/ path changed — ok"
  exit 0
fi

# --- version values --------------------------------------------------------
first_line() { # stdin → first non-blank line with surrounding blanks stripped
  awk '{ sub(/\r$/, ""); sub(/^[ \t]+/, ""); sub(/[ \t]+$/, "") } NF { print; exit }'
}

is_version() { # core of at least M.m, optional -pre / +build suffix
  [[ "$1" =~ ^v?[0-9]+(\.[0-9]+)+(-[0-9A-Za-z][0-9A-Za-z.-]*)?(\+[0-9A-Za-z][0-9A-Za-z.-]*)?$ ]]
}

ver_cmp() { # <a> <b> (both is_version) → prints -1, 0, or 1
  local a="${1#v}" b="${2#v}" a_core b_core a_pre b_pre
  local i n x y x_num y_num
  a="${a%+*}"; b="${b%+*}"
  case "$a" in *-*) a_core="${a%%-*}"; a_pre="${a#*-}" ;; *) a_core="$a"; a_pre="" ;; esac
  case "$b" in *-*) b_core="${b%%-*}"; b_pre="${b#*-}" ;; *) b_core="$b"; b_pre="" ;; esac
  local -a A B
  IFS=. read -r -a A <<<"$a_core" || true
  IFS=. read -r -a B <<<"$b_core" || true
  n=${#A[@]}
  if [ "${#B[@]}" -gt "$n" ]; then n=${#B[@]}; fi
  for (( i = 0; i < n; i++ )); do
    x=$((10#${A[i]:-0}))
    y=$((10#${B[i]:-0}))
    if [ "$x" -gt "$y" ]; then printf '1\n'; return 0; fi
    if [ "$x" -lt "$y" ]; then printf -- '-1\n'; return 0; fi
  done
  # Semver precedence on the pre-release field: a release outranks its own
  # pre-release; two pre-releases compare identifier-by-identifier (numeric
  # identifiers numerically and below alphanumeric ones).
  if [ -z "$a_pre" ] && [ -z "$b_pre" ]; then printf '0\n'; return 0; fi
  if [ -z "$a_pre" ]; then printf '1\n'; return 0; fi
  if [ -z "$b_pre" ]; then printf -- '-1\n'; return 0; fi
  IFS=. read -r -a A <<<"$a_pre" || true
  IFS=. read -r -a B <<<"$b_pre" || true
  n=${#A[@]}
  if [ "${#B[@]}" -gt "$n" ]; then n=${#B[@]}; fi
  for (( i = 0; i < n; i++ )); do
    x="${A[i]:-}"; y="${B[i]:-}"
    if [ -z "$x" ]; then printf -- '-1\n'; return 0; fi
    if [ -z "$y" ]; then printf '1\n'; return 0; fi
    x_num=0; y_num=0
    case "$x" in ''|*[!0-9]*) ;; *) x_num=1 ;; esac
    case "$y" in ''|*[!0-9]*) ;; *) y_num=1 ;; esac
    if [ "$x_num" -eq 1 ] && [ "$y_num" -eq 1 ]; then
      x=$((10#$x)); y=$((10#$y))
      if [ "$x" -gt "$y" ]; then printf '1\n'; return 0; fi
      if [ "$x" -lt "$y" ]; then printf -- '-1\n'; return 0; fi
      continue
    fi
    if [ "$x_num" -eq 1 ]; then printf -- '-1\n'; return 0; fi
    if [ "$y_num" -eq 1 ]; then printf '1\n'; return 0; fi
    if [[ "$x" > "$y" ]]; then printf '1\n'; return 0; fi
    if [[ "$x" < "$y" ]]; then printf -- '-1\n'; return 0; fi
  done
  printf '0\n'
}

ref_state="ok"
ref_ver=""
ref_raw=$(git show "${REF_SHA}:${CP_VERSION}" 2>/dev/null | first_line || true)
if [ -z "$ref_raw" ]; then
  ref_state="missing"
elif is_version "$ref_raw"; then
  ref_ver="$ref_raw"
else
  ref_state="unparseable"
fi

wt_state="ok"
wt_ver=""
wt_raw=""
if [ -f "$CP_VERSION" ]; then
  wt_raw=$(first_line <"$CP_VERSION" || true)
fi
if [ -z "$wt_raw" ]; then
  wt_state="missing"
elif is_version "$wt_raw"; then
  wt_ver="$wt_raw"
else
  wt_state="unparseable"
fi

if [ "$ref_state" = "ok" ]; then
  ref_label="$ref_ver"
else
  ref_label="<$ref_state at $REF>"
fi
if [ "$wt_state" = "ok" ]; then
  wt_label="$wt_ver"
else
  wt_label="<$wt_state in the worktree>"
fi

cp_count=$(printf '%s\n' "$cp_code" | awk 'NF { n++ } END { print n + 0 }')

if [ -z "$cp_code" ]; then
  # Service-only release: the gate exists to catch a stale VERSION riding a
  # code change, so the REF-side value is reported, not gated — a
  # VERSION-only commit is the remediation shape. The value being shipped
  # MUST still parse (fail-closed).
  if [ "$wt_state" != "ok" ]; then
    {
      echo "cp-version: $GATE refuses — control-plane/VERSION is ${wt_state} in the worktree"
      echo "  control-plane/VERSION: $ref_label -> $wt_label"
      echo "  control-plane/VERSION must hold one bare semver line (e.g. 0.7.0)"
      echo "  MUST NOT commit/tag/push until control-plane/VERSION is set"
    } >&2
    exit 1
  fi
  echo "cp-version: only control-plane/VERSION changed ($ref_label -> $wt_label) — ok (service-only release)"
  exit 0
fi

if [ "$ref_state" != "ok" ] || [ "$wt_state" != "ok" ]; then
  {
    echo "cp-version: $GATE refuses — control-plane/ code changed and control-plane/VERSION is not readable on both sides"
    echo "  control-plane/VERSION: $ref_label -> $wt_label"
    echo "  changed control-plane/ paths:"
    printf '%s\n' "$cp_code" | sed 's/^/    /'
    echo "  control-plane/VERSION must hold one bare semver line (e.g. 0.7.0) on both sides (fail-closed, SPEC-010 CDT-692)"
    echo "  MUST NOT commit/tag/push until control-plane/VERSION is bumped"
  } >&2
  exit 1
fi

cmp=$(ver_cmp "$wt_ver" "$ref_ver")
if [ "$cmp" -gt 0 ]; then
  echo "cp-version: control-plane/ code changed with control-plane/VERSION $ref_label -> $wt_label (strictly greater) — ok"
  exit 0
fi

{
  echo "cp-version: $GATE refuses — $cp_count control-plane/ path(s) changed with no control-plane/VERSION bump"
  echo "  control-plane/VERSION: $ref_label -> $wt_label (not strictly greater)"
  echo "  changed control-plane/ paths:"
  printf '%s\n' "$cp_code" | sed 's/^/    /'
  echo "  bump control-plane/VERSION above $ref_ver before this release ships (SPEC-010 CDT-692)"
  echo "  MUST NOT commit/tag/push until control-plane/VERSION is bumped"
} >&2
exit 1
