#!/usr/bin/env bash
# tools/surface-tree-test.sh — CDT-708 tree-shape acceptance suite
# (SPEC-030 `### CDT-708` AC1/AC2/AC6).
#
# Asserts the skill-Surface regime against a tree:
#   - a root `commands/` directory is absent;
#   - `skills/` holds exactly 57 `SKILL.md` — 31 unflagged / 26 flagged;
#   - the 22 former command stems are unflagged and each frontmatter holds
#     `name` == dir, a non-empty `description` and a non-empty `argument-hint`;
#   - the 9 pre-existing user-invocable skills stay unflagged (plan ruling R1 —
#     never assert "the 22 are the only flagless skills");
#   - `.claude-plugin/plugin.json` and `.claude-plugin/marketplace.json`
#     contain no `commands/` path and no per-Surface entry;
#   - no live-scope `commands/` reference remains (AC6 sweep, live tree only);
#   - `control-plane/chief/chief.go` maps `defect` to `skills/debug/SKILL.md`
#     and `epic` to `skills/epic/SKILL.md` (live tree only).
#
# The bites are proven hermetically on the live run: the suite copies the live
# tree into mktemp roots, plants one violation per case and re-invokes itself
# with `--root` — a planted flagged stem, a planted 58th `SKILL.md` and a
# planted flagless extra each exit 1, and an unmutated copy exits 0.
#
# Usage: tools/surface-tree-test.sh [--root <tree>]
#   --root <tree>  run the tree-shape checks against <tree> instead of this
#                  checkout. The git-dependent checks (AC6 sweep, chief.go)
#                  are skipped in that mode; the plant matrix uses it.

set -u

PROG="surface-tree-test.sh"

ROOT_MODE=""
while [ $# -gt 0 ]; do
  case $1 in
    --root)
      if [ $# -lt 2 ] || [ -z "$2" ]; then
        echo "$PROG: --root needs a tree path" >&2
        exit 64
      fi
      ROOT_MODE="$2"
      shift 2
      ;;
    *)
      echo "usage: $PROG [--root <tree>]" >&2
      exit 64
      ;;
  esac
done

if [ -n "$ROOT_MODE" ]; then
  ROOT=$(cd "$ROOT_MODE" 2>/dev/null && pwd) || {
    echo "$PROG: --root '$ROOT_MODE' is not a readable directory" >&2
    exit 64
  }
  LIVE=0
else
  ROOT=$(cd "$(dirname "$0")/.." && pwd)
  LIVE=1
fi

PASS=0
FAIL=0

ok() {
  PASS=$((PASS + 1))
  echo "  ok  $1"
}

bad() {
  FAIL=$((FAIL + 1))
  echo "FAIL  $1"
}

# ---- frontmatter helpers ----------------------------------------------------
# The first frontmatter block: line 1 is the opening fence; the block ends at
# the next fence line. Every Surface frontmatter uses exactly this shape.

first_block() { # first_block <file>
  # BSD sed has no ${/re/d} range-delete; awk is the portable form (the first
  # frontmatter block is lines 2..closing-fence, both fences excluded).
  awk 'NR==1{next} /^---$/{exit} {print}' "$1"
}

skill_flagged() { # skill_flagged <file> — true when the first block flags it
  first_block "$1" | grep -q '^user-invocable:[[:space:]]*false'
}

scalar_value() { # scalar_value <file> <key> — first single-line value
  first_block "$1" | sed -n "s/^$2:[[:space:]]*//p" | head -1
}

description_text() { # description_text <file> — value incl. block-scalar body
  first_block "$1" | awk '
    /^description:/ {
      grab = 1
      v = substr($0, length("description:") + 1)
      sub(/^[ \t]+/, "", v)
      if (v != "" && v != ">" && v != ">-" && v != ">+" \
          && v != "|" && v != "|-" && v != "|+") print v
      next
    }
    grab {
      if ($0 ~ /^[ \t]/) {
        s = $0
        gsub(/^[ \t]+|[ \t]+$/, "", s)
        if (s != "") print s
      } else {
        exit
      }
    }
  '
}

# ---- the normative sets (SPEC-030 `### CDT-708` AC1 + plan ruling R1) -------

STEMS="audit bug-hunt council craft-loop debug doctor epic handoff release-train adjust-agent afk away compact-transcript memory mode recall retro setup spec status tdd-gate worktree"

PRE_UNFLAGGED="kickoff orchestrate brainstorm backlog release ci-watch refactor review-and-commit wrap-ticket"

EXPECT_TOTAL=57
EXPECT_UNFLAGGED=31
EXPECT_FLAGGED=26

# ---- AC1: tree shape --------------------------------------------------------

if [ -d "$ROOT/commands" ]; then
  bad "commands/ is absent"
else
  ok "commands/ is absent"
fi

n_total=$(find "$ROOT/skills" -mindepth 2 -maxdepth 2 -name SKILL.md 2>/dev/null | wc -l)
if [ "$n_total" -eq "$EXPECT_TOTAL" ]; then
  ok "skills/ holds exactly $EXPECT_TOTAL SKILL.md"
else
  bad "skills/ holds exactly $EXPECT_TOTAL SKILL.md (found $n_total)"
fi

n_unflagged=0
n_flagged=0
for f in "$ROOT"/skills/*/SKILL.md; do
  [ -f "$f" ] || continue
  if skill_flagged "$f"; then
    n_flagged=$((n_flagged + 1))
  else
    n_unflagged=$((n_unflagged + 1))
  fi
done

if [ "$n_unflagged" -eq "$EXPECT_UNFLAGGED" ]; then
  ok "exactly $EXPECT_UNFLAGGED unflagged Surfaces"
else
  bad "exactly $EXPECT_UNFLAGGED unflagged Surfaces (found $n_unflagged)"
fi
if [ "$n_flagged" -eq "$EXPECT_FLAGGED" ]; then
  ok "exactly $EXPECT_FLAGGED flagged internals"
else
  bad "exactly $EXPECT_FLAGGED flagged internals (found $n_flagged)"
fi
if [ "$((n_unflagged + n_flagged))" -eq "$EXPECT_TOTAL" ]; then
  ok "flagged + unflagged covers every SKILL.md"
else
  bad "flagged + unflagged covers every SKILL.md ($((n_unflagged + n_flagged)) != $EXPECT_TOTAL)"
fi

for stem in $STEMS; do
  f="$ROOT/skills/$stem/SKILL.md"
  if [ ! -f "$f" ]; then
    bad "stem Surface exists and is unflagged: $stem"
    continue
  fi
  if skill_flagged "$f"; then
    bad "stem Surface exists and is unflagged: $stem"
    continue
  fi
  ok "stem Surface exists and is unflagged: $stem"

  name=$(scalar_value "$f" name)
  if [ "$name" = "$stem" ]; then
    ok "stem frontmatter name == dir: $stem"
  else
    bad "stem frontmatter name == dir: $stem (name: '$name')"
  fi

  desc=$(description_text "$f")
  if [ -n "$desc" ]; then
    ok "stem description is non-empty: $stem"
  else
    bad "stem description is non-empty: $stem"
  fi

  hint=$(scalar_value "$f" argument-hint)
  if [ -n "$hint" ]; then
    ok "stem argument-hint is non-empty: $stem"
  else
    bad "stem argument-hint is non-empty: $stem"
  fi
done

for pre in $PRE_UNFLAGGED; do
  f="$ROOT/skills/$pre/SKILL.md"
  if [ -f "$f" ] && ! skill_flagged "$f"; then
    ok "pre-existing user-invocable skill stays unflagged: $pre"
  else
    bad "pre-existing user-invocable skill stays unflagged: $pre"
  fi
done

# ---- AC2: plugin manifests --------------------------------------------------

for manifest in plugin.json marketplace.json; do
  mf="$ROOT/.claude-plugin/$manifest"
  if [ ! -f "$mf" ]; then
    bad "manifest exists: .claude-plugin/$manifest"
  elif grep -qF 'commands/' "$mf"; then
    bad "manifest holds no commands/ path: .claude-plugin/$manifest"
  else
    ok "manifest holds no commands/ path: .claude-plugin/$manifest"
  fi
done

# ---- AC6: live scope + chief mapping (live tree only) ------------------------

if [ "$LIVE" -eq 1 ]; then
  sweep=$(git -C "$ROOT" grep -nE '(^|[^/])commands/[a-z]' -- \
    skills dsh tools control-plane install.sh uninstall.sh githooks .github \
    package.json README.md AGENTS.md docs/README.md docs/setup.md docs/runbooks \
    2>/dev/null | grep -vE 'docs/commands/')
  if [ -z "$sweep" ]; then
    ok "AC6 live-scope commands/ sweep is empty"
  else
    bad "AC6 live-scope commands/ sweep is empty"
    printf '%s\n' "$sweep" | sed 's/^/      hit: /'
  fi

  chief="$ROOT/control-plane/chief/chief.go"
  if [ ! -f "$chief" ]; then
    bad "chief.go maps defect to skills/debug/SKILL.md (file missing)"
    bad "chief.go maps epic to skills/epic/SKILL.md (file missing)"
  else
    if grep -qE '"defect":[[:space:]]*\{[^}]*skills/debug/SKILL\.md' "$chief"; then
      ok "chief.go maps defect to skills/debug/SKILL.md"
    else
      bad "chief.go maps defect to skills/debug/SKILL.md"
    fi
    if grep -qE '"epic":[[:space:]]*\{[^}]*skills/epic/SKILL\.md' "$chief"; then
      ok "chief.go maps epic to skills/epic/SKILL.md"
    else
      bad "chief.go maps epic to skills/epic/SKILL.md"
    fi
  fi
else
  echo "note: --root mode — AC6 live-scope sweep and chief.go mapping skipped"
fi

# ---- summary ----------------------------------------------------------------

echo "$PROG: pass=$PASS fail=$FAIL"
if [ "$FAIL" -gt 0 ]; then
  exit 1
fi

# ---- hermetic plant matrix (live run only) ----------------------------------
# Each case copies the live tree into a fresh mktemp root, plants one
# violation, and re-invokes this suite with --root: the bite must exit 1. The
# unmutated copy is the negative control and must exit 0.

if [ "$LIVE" -eq 1 ]; then
  SELF=$(cd "$(dirname "$0")" && pwd)/$(basename "$0")
  TMPBASE=$(mktemp -d "${TMPDIR:-/tmp}/surface-tree.XXXXXX")
  trap 'rm -rf "$TMPBASE"' EXIT

  plant_root_case() { # plant_root_case <label> <expect-rc>
    _label=$1
    _want=$2
    _case="$TMPBASE/$_label"
    _out=$(bash "$SELF" --root "$_case" 2>&1)
    _rc=$?
    if [ "$_rc" -eq "$_want" ]; then
      ok "plant bites ($_label): --root run exits $_want"
    else
      bad "plant bites ($_label): --root run exits $_want (got $_rc)"
      printf '%s\n' "$_out" | sed 's/^/      /'
    fi
  }

  make_case_root() { # make_case_root <label> — copy the live tree slice
    _case="$TMPBASE/$1"
    mkdir -p "$_case/.claude-plugin"
    cp -pR "$ROOT/skills" "$_case/skills"
    cp -p "$ROOT/.claude-plugin/plugin.json" \
      "$ROOT/.claude-plugin/marketplace.json" "$_case/.claude-plugin/"
  }

  # 1. clean copy → exit 0 (the negative control)
  make_case_root clean
  plant_root_case clean 0

  # 2. planted flagged stem → exit 1
  make_case_root flagged-stem
  _f="$TMPBASE/flagged-stem/skills/audit/SKILL.md"
  {
    printf '%s\n' '---' 'user-invocable: false'
    tail -n +2 "$_f"
  } > "$_f.inject" && mv "$_f.inject" "$_f"
  plant_root_case flagged-stem 1

  # 3. planted 58th SKILL.md (a well-formed flagged skill) → exit 1
  make_case_root extra-flagged
  _d="$TMPBASE/extra-flagged/skills/zz-plant"
  mkdir -p "$_d"
  {
    printf '%s\n' '---' 'name: zz-plant' 'description: planted fixture.' \
      'argument-hint: "<x>"' 'user-invocable: false' '---'
  } > "$_d/SKILL.md"
  plant_root_case extra-flagged 1

  # 4. planted flagless extra → the counts bite → exit 1
  make_case_root extra-flagless
  _d="$TMPBASE/extra-flagless/skills/zz-plant"
  mkdir -p "$_d"
  {
    printf '%s\n' '---' 'name: zz-plant' 'description: planted fixture.' \
      'argument-hint: "<x>"' '---'
  } > "$_d/SKILL.md"
  plant_root_case extra-flagless 1

  echo "$PROG: plant matrix pass=$PASS fail=$FAIL (total)"
  if [ "$FAIL" -gt 0 ]; then
    exit 1
  fi
fi

exit 0
