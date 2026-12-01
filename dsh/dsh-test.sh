#!/usr/bin/env bash
# dsh/dsh-test.sh — suite for the DeepSeek Harness (DSH) bundle layer:
# the root package.json manifest, cordis.patch.yml, and dsh/index.js.
# Run: bash dsh/dsh-test.sh          (cwd is ignored; the repo root is derived)
#
# Dependencies: bash 3.2 and node only. The DSH runtime is NOT needed — every
# check is a manifest/Markdown invariant, so the suite runs in a bare clone and
# in CI (SPEC-030 R18 skip protocol: no node -> exit 77).
#
# Why these invariants: DSH installs this repo as one npm package (a "bundle").
# It reads package.json's `dsh.bundle.patch`, composes the rows of
# cordis.patch.yml, and loads dsh/index.js, which then registers the repo's
# skills and role briefs. All three are contract surfaces: a silent
# break makes the plugin vanish inside DSH with no symptom in this repo, so the
# contract is gated here instead.
set -uo pipefail

PROG="dsh/dsh-test.sh"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT" || { echo "$PROG: cannot enter $ROOT" >&2; exit 1; }

. tests/lib/skip.sh
. tests/lib/check.sh
. tests/lib/assert.sh

require_cmd node

pass=0
fail=0
PASS=0
FAIL=0

MANIFEST=package.json
PATCH=cordis.patch.yml
ADAPTER=dsh/index.js

# DSH slash-command names share the grammar in @deepseek-ai/dsh-commands. The
# Surfaces are served as user-invocable skills, so their names ride the host's
# own `/name` invocation and must satisfy this grammar.
COMMAND_GRAMMAR='^[a-z][a-z0-9]*(-[a-z0-9]+)*$'
# Skill names share the kebab grammar in @deepseek-ai/dsh-skill.
SKILL_GRAMMAR='^[a-z0-9]+(-[a-z0-9]+)*$'
# Commands DSH itself ships; a dev-team Surface shadowing one is a bug.
DSH_BUILTIN_COMMANDS="compact export feedback goal permission plan"

# ---- 1. manifest ----------------------------------------------------------

facts=$(node -e '
const fs = require("node:fs");
const p = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
const bundle = (p.dsh && p.dsh.bundle) || {};
const out = {
  name: p.name,
  version: p.version,
  type: p.type,
  main: p.main,
  patch: bundle.patch,
  listed: bundle.listedByDefault,
  files: (p.files || []).join(","),
  dotExport: (p.exports && p.exports["."]) || "",
  patchExport: (p.exports && p.exports["./cordis.patch.yml"]) || "",
  peers: Object.keys(p.peerDependencies || {}).join(","),
  deps: Object.keys(p.dependencies || {}).join(","),
  depSpecs: Object.keys(p.dependencies || {}).map(
    (k) => k + "=" + p.dependencies[k]).join(",")
};
for (const key of Object.keys(out)) console.log(key + "=" + (out[key] === undefined ? "" : out[key]));
' "$MANIFEST") || { echo "$PROG: $MANIFEST is not valid JSON" >&2; exit 1; }

fact() { printf '%s\n' "$facts" | sed -n "s/^$1=//p" | head -1; }

assert_match "manifest name is npm-safe" "$(fact name)" '^[a-z0-9][a-z0-9._-]*$'
assert_eq "manifest declares type: module" "$(fact type)" "module"
assert_eq "bundle patch is declared" "$(fact patch)" "./$PATCH"
assert_eq "bundle is listed in the plugin manager" "$(fact listed)" "true"
assert_eq "entry point is the DSH adapter" "$(fact main)" "$ADAPTER"
assert_eq "self export resolves to the adapter" "$(fact dotExport)" "./$ADAPTER"
assert_eq "patch is exported for the loader" "$(fact patchExport)" "./$PATCH"
assert_eq "peer set is cordis only" "$(fact peers)" "@deepseek-ai/cordis"

# Every surface DSH must receive has to survive packing (`files`) and exist.
for entry in skills agents dsh cordis.patch.yml .claude-plugin; do
  assert_contains "files declares $entry" "$(fact files)" "$entry"
  check "packed path exists: $entry" test -e "$entry"
done

# Exact pins: the DSH compatibility check matches a `@deepseek-ai/dsh*`
# requirement against the running runtime, so a range can silently install a
# second copy of a service package into the profile.
deps=$(fact deps)
for spec_pair in $(printf '%s\n' "$(fact depSpecs)" | tr ',' ' '); do
  dep=${spec_pair%%=*}
  spec=${spec_pair#*=}
  [ -n "$dep" ] && [ "$dep" != "$spec" ] || continue
  case "$spec" in
    *'^'*|*'~'*|*'*'*) fail_line "pinned dependency: $dep=$spec" ;;
    *) pass_line "pinned dependency: $dep=$spec" ;;
  esac
done

# Version parity with the plugin manifest (SPEC-002 keeps plugin.json and
# CHANGELOG.md in step; the bundle must not drift ahead of either).
plugin_version=$(sed -n 's/.*"version"[ ]*:[ ]*"\([^"]*\)".*/\1/p' .claude-plugin/plugin.json | head -1)
assert_eq "bundle version matches .claude-plugin/plugin.json" "$(fact version)" "$plugin_version"

# ---- 2. patch -------------------------------------------------------------

for needle in '- insert:' 'id: dev-team' 'name: ./dsh/index.js'; do
  if grep -qF -- "$needle" "$PATCH"; then
    pass_line "patch declares: $needle"
  else
    fail_line "patch declares: $needle"
  fi
done
check "patch module target exists" test -f "dsh/index.js"

# ---- 3. adapter -----------------------------------------------------------

check "adapter parses as ESM" node --check "$ADAPTER"

# DSH installs a path bundle as a symlink into the profile, so a bare
# `@deepseek-ai/…` import resolves from THIS repo — where no DSH package is
# installed — and the row dies with ERR_MODULE_NOT_FOUND at composition. The
# adapter imports node: builtins only, and the bundle ships no dependencies.
imports=$(sed -n 's/^import .*from ".*//p' "$ADAPTER" | sed -n 's/.*"\([^"]*\)"/\1/p')
bare_imports=""
for spec in $imports; do
  case "$spec" in node:*) continue ;; esac
  bare_imports="$bare_imports $spec"
done
assert_eq "adapter imports node: builtins only" "$(printf '%s' "$bare_imports" | sed 's/^ *//')" ""
assert_eq "bundle ships no runtime dependencies" "$(fact deps)" ""

# ---- 4. surfaces the adapter serves --------------------------------------

front() { # front <file> <key> -- first frontmatter value for <key>
  sed -n '/^---[ ]*$/,$p' "$1" | sed -n '2,/^---[ ]*$/p' | sed -n "s/^$2:[ ]*//p" | head -1
}

# The 22 Surfaces: the former command stems, each now a user-invocable
# `skills/<name>/SKILL.md` (SPEC-030 ### CDT-708 AC1). The adapter registers no
# commands of its own, so each name is the slash command the DSH `/` menu
# offers, and each frontmatter has to carry the fields the menu needs. The nine
# pre-existing user-invocable skills join this set in the menu (design call e)
# and are covered by the all-skills checks below; this list is the contract.
SURFACES="audit bug-hunt council craft-loop debug doctor epic handoff release-train adjust-agent afk away compact-transcript memory mode recall retro setup spec status tdd-gate worktree"

skill_dirs=$(for d in skills/*/; do [ -f "${d}SKILL.md" ] && basename "$d"; done)
[ -n "$skill_dirs" ] || fail_line "skills/*/SKILL.md exist"

surface_count=0
surface_names=""
for dir in $SURFACES; do
  file="skills/$dir/SKILL.md"
  if [ ! -f "$file" ]; then
    fail_line "surface skill exists: $dir"
    continue
  fi
  pass_line "surface skill exists: $dir"
  name=$(front "$file" name)
  desc=$(front "$file" description)
  hint=$(front "$file" argument-hint)
  surface_count=$((surface_count + 1))
  surface_names="$surface_names $name"
  assert_eq "surface file/name agree: $dir" "$name" "$dir"
  assert_match "surface name is DSH-valid: $dir" "$name" "$COMMAND_GRAMMAR"
  [ -n "$desc" ] && pass_line "surface has description: $dir" || fail_line "surface has description: $dir"
  [ -n "$hint" ] && pass_line "surface has argument-hint: $dir" || fail_line "surface has argument-hint: $dir"
  if [ "$(front "$file" user-invocable)" = "false" ]; then
    fail_line "surface is user-invocable: $dir"
  else
    pass_line "surface is user-invocable: $dir"
  fi
  for builtin in $DSH_BUILTIN_COMMANDS; do
    [ "$name" = "$builtin" ] && fail_line "surface does not shadow DSH builtin: $dir"
  done
done
assert_eq "surface names are unique" "$(printf '%s\n' $surface_names | sort | uniq -d)" ""

# The adapter registers no commands of its own (AC5): the skill provider is the
# only slash surface, so a `ctx.commands` call site, a commands root, a command
# grammar, or a `commands` service in `inject` is a regression.
assert_eq "adapter declares the skills service only" \
  "$(sed -n 's/^export const inject = \[//p' "$ADAPTER" | sed 's/\].*//;s/"//g;s/, */ /g')" "skills"
for needle in 'ctx.commands' 'commandsRoot' 'COMMAND_NAME'; do
  if grep -qF -- "$needle" "$ADAPTER"; then
    fail_line "adapter registers no commands: $needle"
  else
    pass_line "adapter registers no commands: $needle"
  fi
done
check "the repo serves no command directory" test ! -e commands

# Registered-name counts the adapter produces from this tree: 22 slash Surfaces,
# 57 provider skills (the flag hides a skill from the menu, not from the
# catalog), 14 role briefs.
assert_eq "registered slash Surfaces" "$surface_count" "22"
assert_eq "registered provider skills" "$(printf '%s\n' $skill_dirs | wc -l | tr -d ' ')" "57"
assert_eq "registered role briefs" "$(ls agents/*.md | wc -l | tr -d ' ')" "14"

for file in agents/*.md; do
  stem=$(basename "$file" .md)
  name=$(front "$file" name)
  desc=$(front "$file" description)
  assert_eq "role file/name agree: $stem" "$name" "$stem"
  assert_match "role skill name is valid: dev-team-$stem" "dev-team-$name" "$SKILL_GRAMMAR"
  [ -n "$desc" ] && pass_line "role has description: $stem" || fail_line "role has description: $stem"
done
dupes=$(for file in agents/*.md; do front "$file" name; done | sort | uniq -d)
assert_eq "role names are unique" "$dupes" ""

for dir in $skill_dirs; do
  name=$(front "skills/$dir/SKILL.md" name)
  desc=$(front "skills/$dir/SKILL.md" description)
  assert_eq "skill dir/name agree: $dir" "$name" "$dir"
  assert_match "skill name is valid: $name" "$name" "$SKILL_GRAMMAR"
  [ -n "$desc" ] && pass_line "skill has description: $dir" || fail_line "skill has description: $dir"
done
dupes=$(for dir in $skill_dirs; do front "skills/$dir/SKILL.md" name; done | sort | uniq -d)
assert_eq "skill names are unique" "$dupes" ""

# AC5: across the whole registration set — 57 provider skills plus the 14
# `dev-team-<role>` runtime skills — no registered name appears twice.
registered=$( { for dir in $skill_dirs; do front "skills/$dir/SKILL.md" name; done
  for file in agents/*.md; do printf 'dev-team-%s\n' "$(front "$file" name)"; done; } | sort)
assert_eq "registered names are unique across sets" "$(printf '%s\n' "$registered" | uniq -d)" ""
assert_eq "registered names total" "$(printf '%s\n' "$registered" | wc -l | tr -d ' ')" "71"

# The adapter addresses these roots by name; a rename breaks it silently.
check "adapter reads skills/ agents/" test -d skills -a -d agents

# ---- report ---------------------------------------------------------------

echo "$PROG: pass=$((pass + PASS)) fail=$((fail + FAIL))"
[ "$fail" -eq 0 ] && [ "$FAIL" -eq 0 ]
