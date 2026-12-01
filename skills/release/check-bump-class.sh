#!/usr/bin/env bash
# SPEC-010 bump-class gate: a new unflagged skills/<name>/SKILL.md requires
# minor or major.
# Pure subprocess — no LLM, no network, no index mutation.
#
# Usage:
#   check-bump-class.sh                 # worktree+index vs HEAD (/release)
#   check-bump-class.sh --cached        # index vs HEAD (pre-commit)
#   check-bump-class.sh --against REF   # same as default but vs REF
#   check-bump-class.sh --commit REV    # REV vs its parent (CI)
#   check-bump-class.sh --range BASE..TIP  # each non-merge commit in the range (CI)
#
# Exit: 0 ok · 1 new Surface with patch/none, or a minor/major bump whose
#   SECURITY.md supported-versions table lags the new minor · 64 usage
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
DETECT="$HERE/detect-surfaces.sh"

usage() {
  cat >&2 <<'EOF'
Usage: check-bump-class.sh [--cached] [--against REF] [--commit REV] [--range BASE..TIP]

A newly added skills/<name>/SKILL.md whose frontmatter carries no
`user-invocable: false` requires plugin.json to bump minor or major (not
patch, not unchanged). Edits to existing skills, skills flagged
`user-invocable: false`, and files under skills/<name>/ other than
SKILL.md are not a new Surface.

Version classification uses the X.Y.Z core. Equal cores with a different
full string classify on the core's own shape (X.0.0 major, X.Y.0 minor,
else patch). A release followed by a pre-release of the same core is
invalid, and so is a pre-release pair of the same core whose pre-release
number goes down.

--range BASE..TIP runs commit mode (self-invoked) over every non-merge
commit in the range and reports each failing commit.

Exit 0 ok; 1 bump-class violation; 64 usage. Does not mutate the index.
EOF
}

MODE=worktree
AGAINST=""
COMMIT=""
RANGE=""
has_cached=0
has_against=0
has_commit=0
has_range=0

while [ $# -gt 0 ]; do
  case "$1" in
    --cached) MODE=cached; has_cached=1; shift ;;
    --against)
      [ $# -ge 2 ] && [ -n "${2:-}" ] || { echo "check-bump-class.sh: --against requires a ref" >&2; usage; exit 64; }
      AGAINST="$2"
      has_against=1
      shift 2
      ;;
    --commit)
      [ $# -ge 2 ] && [ -n "${2:-}" ] || { echo "check-bump-class.sh: --commit requires a rev" >&2; usage; exit 64; }
      MODE=commit
      COMMIT="$2"
      has_commit=1
      shift 2
      ;;
    --range)
      [ $# -ge 2 ] && [ -n "${2:-}" ] || { echo "check-bump-class.sh: --range requires BASE..TIP" >&2; usage; exit 64; }
      MODE=range
      RANGE="$2"
      has_range=1
      shift 2
      ;;
    -h|--help) usage; exit 64 ;;
    --*)
      echo "check-bump-class.sh: unknown flag: $1" >&2
      usage
      exit 64
      ;;
    *)
      echo "check-bump-class.sh: unexpected argument: $1" >&2
      usage
      exit 64
      ;;
  esac
done

if [ "$has_range" -eq 1 ] && { [ "$has_cached" -eq 1 ] || [ "$has_against" -eq 1 ] || [ "$has_commit" -eq 1 ]; }; then
  echo "check-bump-class.sh: --range is mutually exclusive with --commit/--cached/--against" >&2
  usage
  exit 64
fi

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "check-bump-class.sh: not a git repository" >&2
  exit 64
fi

ROOT=$(git rev-parse --show-toplevel)
cd "$ROOT"

json_ver() {
  # stdin → first "version": "x.y.z"
  sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1
}

strip_v() {
  local v="$1"
  v="${v#v}"
  printf '%s\n' "$v"
}

split_core_pre() {
  # $1 = v-stripped version. Sets CORE_OUT (before -pre, after stripping +build)
  # and PRE_OUT (the -pre... tail, without the leading '-'; empty if none).
  local v="$1"
  v="${v%%+*}"
  case "$v" in
    *-*) CORE_OUT="${v%%-*}"; PRE_OUT="${v#*-}" ;;
    *)   CORE_OUT="$v"; PRE_OUT="" ;;
  esac
}

parse_core() {
  # $1 = core string. On success prints "M m p" and returns 0; else returns 1.
  local core="$1" parts
  case "$core" in
    ''|*[!0-9.]*) return 1 ;;
  esac
  IFS=. read -ra parts <<<"$core"
  [ "${#parts[@]}" -eq 3 ] || return 1
  local M="${parts[0]}" m="${parts[1]}" p="${parts[2]}"
  [ -n "$M" ] && [ -n "$m" ] && [ -n "$p" ] || return 1
  printf '%s %s %s\n' "$M" "$m" "$p"
}

core_line_class() {
  # $1 $2 $3 = M m p of a core. Echoes the core's own line class.
  if [ "$2" -eq 0 ] && [ "$3" -eq 0 ]; then
    printf '%s\n' major
  elif [ "$3" -eq 0 ]; then
    printf '%s\n' minor
  else
    printf '%s\n' patch
  fi
}

pre_seq() {
  # $1 = pre-release tail without the leading '-' (e.g. "pre.1"). Prints the
  # numeric pre-release sequence; returns 1 for any tail that is not exactly
  # 'pre.<digits>' (rc.1, alpha, pre.1.2), so the caller skips the comparison
  # rather than doing arithmetic on a non-number.
  local t="$1"
  case "$t" in
    pre.*) t="${t#pre.}" ;;
    *) return 1 ;;
  esac
  case "$t" in
    ''|*[!0-9]*) return 1 ;;
  esac
  printf '%s\n' "$t"
}

bump_class() {
  local old new ocore opre ncore npre oparts nparts oM om op nM nm np opre_n npre_n
  old=$(strip_v "$1")
  new=$(strip_v "$2")
  if [ "$old" = "$new" ]; then
    printf '%s\n' none
    return 0
  fi
  split_core_pre "$old"; ocore="$CORE_OUT"; opre="$PRE_OUT"
  split_core_pre "$new"; ncore="$CORE_OUT"; npre="$PRE_OUT"
  oparts=$(parse_core "$ocore") || { printf '%s\n' invalid; return 0; }
  nparts=$(parse_core "$ncore") || { printf '%s\n' invalid; return 0; }
  read -r oM om op <<<"$oparts"
  read -r nM nm np <<<"$nparts"
  # Same-core pair: classify on the core's own shape. CDT-633 (SPEC-010
  # "Pre-release arc scheme" P2) keeps this rule for pre-release pairs and
  # adds no class string. Two moves are invalid: a release followed by a
  # pre-release of the same core (opre empty, npre set), and a pre→pre pair
  # whose number goes down (SPEC-010 AC1) — 2.0.0-pre.2 → 2.0.0-pre.1. An
  # equal number never reaches here; the old = new check above returns none.
  # Every other pair — pre→pre upward and pre→final — falls through to the
  # core's line class, so 2.0.0-pre.1 → 2.0.0-pre.2 and 2.0.0-pre.9 → 2.0.0
  # are both major. A move to a different core classifies numerically below.
  if [ "$ocore" = "$ncore" ]; then
    if [ -z "$opre" ] && [ -n "$npre" ]; then
      printf '%s\n' invalid
      return 0
    fi
    # A pre→pre pair compares on the pre-release number. A tail that is not
    # 'pre.<digits>' carries no number to compare, so the pair keeps the
    # core's line class (SPEC-010 B2 behavior unchanged).
    if [ -n "$opre" ] && [ -n "$npre" ] && opre_n=$(pre_seq "$opre") \
       && npre_n=$(pre_seq "$npre") && [ "$npre_n" -lt "$opre_n" ]; then
      printf '%s\n' invalid
      return 0
    fi
    core_line_class "$nM" "$nm" "$np"
    return 0
  fi
  if [ "$nM" -gt "$oM" ]; then
    printf '%s\n' major
  elif [ "$nM" -eq "$oM" ] && [ "$nm" -gt "$om" ]; then
    printf '%s\n' minor
  elif [ "$nM" -eq "$oM" ] && [ "$nm" -eq "$om" ] && [ "$np" -gt "$op" ]; then
    printf '%s\n' patch
  else
    printf '%s\n' invalid
  fi
}

security_gate() {
  # SECURITY.md supported-versions pre-gate (SKILL.md Step 3d): on a
  # minor/major bump the table must track the new plugin.json minor. Reads
  # the same snapshot as the version (index for --cached, the commit tree
  # for --commit, the worktree file otherwise). Fails closed — a missing
  # file or an unparseable table is a violation, not a skip.
  local klass="$1" new="$2" sec="" sec_min="" new_min=""
  case "$klass" in
    minor|major) ;;
    *) return 0 ;;
  esac
  case "$MODE" in
    cached) sec=$(git show ":SECURITY.md" 2>/dev/null) || sec="" ;;
    commit) sec=$(git show "${COMMIT}:SECURITY.md" 2>/dev/null) || sec="" ;;
    *)      [ -f "$ROOT/SECURITY.md" ] && sec=$(cat "$ROOT/SECURITY.md") ;;
  esac
  new_min=$(strip_v "$new")
  new_min="${new_min%%+*}"
  new_min="${new_min%%-*}"
  new_min="${new_min%.*}"
  sec_min=$(printf '%s\n' "$sec" | sed -n 's/^|[[:space:]]*\([0-9][0-9]*\.[0-9][0-9]*\)\.x[[:space:]]*|[[:space:]]*Yes[[:space:]]*|/\1/p' | head -1)
  if [ -n "$sec_min" ] && [ "$sec_min" = "$new_min" ]; then
    return 0
  fi
  {
    echo "bump-class: $klass bump $old_ver -> $new_ver but the SECURITY.md supported-versions table does not track minor $new_min"
    echo "  SECURITY.md table minor: ${sec_min:-<none>}"
    echo "  run gen-supported-versions.sh --write and stage SECURITY.md (SKILL.md Step 3d)"
    echo "  MUST NOT commit/tag/push"
  } >&2
  return 1
}

if [ "$MODE" = "range" ]; then
  case "$RANGE" in
    *..*) RBASE="${RANGE%%..*}"; RTIP="${RANGE#*..}" ;;
    *)
      echo "check-bump-class.sh: --range requires BASE..TIP" >&2
      exit 64
      ;;
  esac
  if [ -z "$RBASE" ] || [ -z "$RTIP" ]; then
    echo "check-bump-class.sh: --range requires BASE..TIP" >&2
    exit 64
  fi
  git rev-parse --verify "${RBASE}^{commit}" >/dev/null 2>&1 || {
    echo "check-bump-class.sh: unresolvable --range base: $RBASE" >&2
    exit 64
  }
  git rev-parse --verify "${RTIP}^{commit}" >/dev/null 2>&1 || {
    echo "check-bump-class.sh: unresolvable --range tip: $RTIP" >&2
    exit 64
  }
  range_commits=()
  while IFS= read -r rc_line; do
    [ -n "$rc_line" ] || continue
    range_commits+=("$rc_line")
  done < <(git rev-list --no-merges --reverse "${RBASE}..${RTIP}")
  if [ "${#range_commits[@]}" -eq 0 ]; then
    echo "bump-class: empty range — ok"
    exit 0
  fi
  range_failed=0
  for rc_commit in "${range_commits[@]}"; do
    rc_out=$(bash "$0" --commit "$rc_commit" 2>&1) && rc_rc=0 || rc_rc=$?
    if [ "$rc_rc" -ne 0 ]; then
      range_failed=1
      rc_short=$(git rev-parse --short "$rc_commit")
      echo "bump-class: ${rc_short}: ${rc_out}" >&2
    fi
  done
  if [ "$range_failed" -eq 1 ]; then
    exit 1
  fi
  exit 0
fi

# Surface collection is delegated to detect-surfaces.sh (SPEC-041 AC8 —
# shared helper, no private copy here). It prints added unflagged
# skills/<name>/SKILL.md paths, one per line.
added=()
old_ver=""
new_ver=""

if [ "$MODE" = "commit" ]; then
  COMMIT=$(git rev-parse --verify "${COMMIT}^{commit}" 2>/dev/null) || {
    echo "check-bump-class.sh: unresolvable --commit" >&2
    exit 64
  }
  if ! git rev-parse --verify "${COMMIT}^" >/dev/null 2>&1; then
    echo "check-bump-class.sh: --commit has no parent (skip)" >&2
    exit 0
  fi
  added=()
  while IFS= read -r _line; do added+=("$_line"); done < <(bash "$DETECT" --commit "$COMMIT")
  old_ver=$(git show "${COMMIT}^:.claude-plugin/plugin.json" 2>/dev/null | json_ver || true)
  new_ver=$(git show "${COMMIT}:.claude-plugin/plugin.json" 2>/dev/null | json_ver || true)
else
  if [ -z "$AGAINST" ]; then
    AGAINST=HEAD
  fi
  git rev-parse --verify "$AGAINST" >/dev/null 2>&1 || {
    echo "check-bump-class.sh: unresolvable --against $AGAINST" >&2
    exit 64
  }
  if [ "$MODE" = "cached" ]; then
    added=()
    while IFS= read -r _line; do added+=("$_line"); done < <(bash "$DETECT" --cached "$AGAINST")
    new_ver=$(git show ":.claude-plugin/plugin.json" 2>/dev/null | json_ver || true)
  else
    added=()
    while IFS= read -r _line; do added+=("$_line"); done < <(bash "$DETECT" --against "$AGAINST")
    # Untracked skills/<name>/SKILL.md ( /release runs this before git add )
    # are counted inside detect-surfaces.sh --against.
    if [ -f .claude-plugin/plugin.json ]; then
      new_ver=$(json_ver < .claude-plugin/plugin.json || true)
    fi
  fi
  old_ver=$(git show "${AGAINST}:.claude-plugin/plugin.json" 2>/dev/null | json_ver || true)
fi

old_ver=${old_ver:-0.0.0}
new_ver=${new_ver:-}
klass=$(bump_class "$old_ver" "$new_ver")

# Pre-gate runs before the Surface predicate: a stale table fails even with
# no new Surfaces, so the miss surfaces before the full suite.
security_gate "$klass" "$new_ver" || exit 1

if [ "${#added[@]}" -eq 0 ]; then
  echo "bump-class: no new Surfaces — ok"
  exit 0
fi

if [ -z "$new_ver" ]; then
  echo "bump-class: new Surface(s) but plugin.json version unreadable" >&2
  printf '  %s\n' "${added[@]}" >&2
  echo "  new Surfaces require a minor or major bump (AGENTS.md)" >&2
  echo "  MUST NOT commit/tag/push" >&2
  exit 1
fi

case "$klass" in
  minor|major)
    echo "bump-class: ${#added[@]} new Surface(s), $old_ver -> $new_ver ($klass) — ok"
    exit 0
    ;;
esac

echo "bump-class: new Surface(s) require a minor or major bump, not ${klass}" >&2
printf '  %s\n' "${added[@]}" >&2
echo "  plugin.json: $old_ver -> $new_ver ($klass)" >&2
echo "  AGENTS.md: new Surfaces = minor" >&2
echo "  MUST NOT commit/tag/push" >&2
exit 1
