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
# skills, commands and role briefs. All three are contract surfaces: a silent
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

# DSH slash-command names share the grammar in @deepseek-ai/dsh-commands.
COMMAND_GRAMMAR='^[a-z][a-z0-9]*(-[a-z0-9]+)*$'
# Skill names share the kebab grammar in @deepseek-ai/dsh-skill.
SKILL_GRAMMAR='^[a-z0-9]+(-[a-z0-9]+)*$'
# Commands DSH itself ships; a bundle command shadowing one is a bug.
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
for entry in skills commands agents dsh cordis.patch.yml .claude-plugin; do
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

commands=$(ls commands/*.md 2>/dev/null)
[ -n "$commands" ] || fail_line "commands/*.md exist"

for file in $commands; do
  stem=$(basename "$file" .md)
  name=$(front "$file" name)
  desc=$(front "$file" description)
  hint=$(front "$file" argument-hint)
  assert_eq "command file/name agree: $stem" "$name" "$stem"
  assert_match "command name is DSH-valid: $stem" "$name" "$COMMAND_GRAMMAR"
  [ -n "$desc" ] && pass_line "command has description: $stem" || fail_line "command has description: $stem"
  [ -n "$hint" ] && pass_line "command has argument-hint: $stem" || fail_line "command has argument-hint: $stem"
  for builtin in $DSH_BUILTIN_COMMANDS; do
    [ "$name" = "$builtin" ] && fail_line "command does not shadow DSH builtin: $stem"
  done
done
dupes=$(for file in $commands; do front "$file" name; done | sort | uniq -d)
assert_eq "command names are unique" "$dupes" ""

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

skill_dirs=$(for d in skills/*/; do [ -f "${d}SKILL.md" ] && basename "$d"; done)
[ -n "$skill_dirs" ] || fail_line "skills/*/SKILL.md exist"
for dir in $skill_dirs; do
  name=$(front "skills/$dir/SKILL.md" name)
  desc=$(front "skills/$dir/SKILL.md" description)
  assert_eq "skill dir/name agree: $dir" "$name" "$dir"
  assert_match "skill name is valid: $name" "$name" "$SKILL_GRAMMAR"
  [ -n "$desc" ] && pass_line "skill has description: $dir" || fail_line "skill has description: $dir"
done
dupes=$(for dir in $skill_dirs; do front "skills/$dir/SKILL.md" name; done | sort | uniq -d)
assert_eq "skill names are unique" "$dupes" ""

# The adapter addresses these roots by name; a rename breaks it silently.
check "adapter reads skills/ commands/ agents/" test -d skills -a -d commands -a -d agents

# ---- report ---------------------------------------------------------------

echo "$PROG: pass=$((pass + PASS)) fail=$((fail + FAIL))"
[ "$fail" -eq 0 ] && [ "$FAIL" -eq 0 ]
