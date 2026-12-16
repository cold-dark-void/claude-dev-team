#!/usr/bin/env bash
# SPEC-030 smoke-harness bite-test. Run: bash tools/smoke/test.sh
#
# Proves the gate BITES: each broken fixture -> exit 1 with a FAIL line naming
# the right reason; clean inputs -> exit 0; live no-arg run -> exit 0; the
# `bash template` opt-out is not a hole (syntax skipped, frontmatter still
# enforced); usage errors -> exit 64; and no-arg output is deterministic.
#
# Static bite-test only: it invokes the harness, never the discovered bodies.
# All temp material lives under mktemp -d and is removed on EXIT. No git
# checkout is used to revert anything (the suite writes only under TMP).
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
RUN="$HERE/run.sh"
FIX="$HERE/fixtures"
REPO_ROOT=$(cd "$HERE/../.." && pwd)

PASS=0
FAIL=0
OUT=""
RC=0

TMP=$(mktemp -d "${TMPDIR:-/tmp}/smoke-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

pass() { PASS=$((PASS + 1)); }
fail() { # fail <message>
  FAIL=$((FAIL + 1))
  echo "FAIL: $1"
  [ -n "$OUT" ] && echo "$OUT" | head -5
}

run_smoke() { # run_smoke <args...> — captures OUT + RC
  OUT=$(bash "$RUN" "$@" 2>&1)
  RC=$?
}

expect_exit() { # expect_exit <want> <label>
  if [ "$RC" -eq "$1" ]; then pass; else
    fail "$2: got exit $RC, want $1"
  fi
}

expect_out() { # expect_out <substring> <label>
  if echo "$OUT" | grep -qF "$1"; then pass; else
    fail "$2: output missing '$1'"
  fi
}

expect_not_out() { # expect_not_out <substring> <label>
  if echo "$OUT" | grep -qF "$1"; then
    fail "$2: output unexpectedly contains '$1'"
  else pass; fi
}

# ---------------------------------------------------------------------------
# Case 1: each broken fixture -> exit 1 AND FAIL line names the right reason.
# ---------------------------------------------------------------------------

# 1a. bad-frontmatter: missing `name` field.
run_smoke "$FIX/bad-frontmatter/command.md"
expect_exit 1 "bad-frontmatter"
expect_out "FAIL" "bad-frontmatter emits FAIL"
expect_out "bad-frontmatter/command.md" "bad-frontmatter names the file"
expect_out "name" "bad-frontmatter reason names the missing field"

# 1b. bad-yaml: frontmatter does not parse cleanly. The stdlib parser folds the
# malformed indented line into the prior key, so `description` never appears —
# the fixture's defect is the malformed indented line 3 (unparseable
# frontmatter), which is a frontmatter defect either way. Assert exit 1 + a
# frontmatter reason, not the exact wording (the stdlib parser's fold behavior
# is an implementation detail).
run_smoke "$FIX/bad-yaml/command.md"
expect_exit 1 "bad-yaml"
expect_out "FAIL" "bad-yaml emits FAIL"
expect_out "bad-yaml/command.md" "bad-yaml names the file"
expect_out "frontmatter" "bad-yaml reason names a frontmatter defect"

# 1c. bad-fence: a bash fence that fails bash -n; reason names the line range.
run_smoke "$FIX/bad-fence/command.md"
expect_exit 1 "bad-fence"
expect_out "FAIL" "bad-fence emits FAIL"
expect_out "bad-fence/command.md" "bad-fence names the file"
expect_out "bash fence at lines" "bad-fence reason names the fence line range"
expect_out "bash -n" "bad-fence reason cites bash -n"

# 1d. bad-engine: a .sh that fails bash -n; reason names the script + bash -n.
run_smoke "$FIX/bad-engine/engine.sh"
expect_exit 1 "bad-engine"
expect_out "FAIL" "bad-engine emits FAIL"
expect_out "bad-engine/engine.sh" "bad-engine names the script"
expect_out "bash -n" "bad-engine reason cites bash -n"

# ---------------------------------------------------------------------------
# Case 2: clean fixture dir -> exit 0 (valid surface + valid engine script).
# ---------------------------------------------------------------------------
run_smoke "$FIX/clean/command.md" "$FIX/clean/engine.sh"
expect_exit 0 "clean fixtures"
expect_out "PASS $FIX/clean/command.md" "clean surface PASSes"
expect_out "PASS $FIX/clean/engine.sh" "clean engine PASSes"
expect_out "2 checked, 0 failed" "clean summary is 2 checked 0 failed"

# ---------------------------------------------------------------------------
# Case 3: no-arg run over a hermetic mktemp git repo -> exit 0. The old live-
# tree form assumed the checkout is smoke-green on THIS host — macOS bash 3.2
# fails a fence bash -n that Linux bash 5 accepts — so the inputs are built
# hermetically instead. The gate still fails (never skips) when discovery or
# the gate breaks: the summary must count all three target kinds, and a broken
# script under a fixtures segment must stay excluded from the output.
# (CDT-708: the former command-file surface is a skills/<name>/SKILL.md; the
# retired-directory FAIL row is proven in case 12.)
# ---------------------------------------------------------------------------
HERM="$TMP/herm"
mkdir -p "$HERM/skills/herm-command" "$HERM/skills/ok-skill" "$HERM/agents" "$HERM/tools/fixtures" "$HERM/control-plane"
{
  printf -- '---\n'
  printf 'name: herm-command\n'
  printf 'description: Use when the hermetic no-arg run needs a fenced clean surface.\n'
  printf -- '---\n\n'
  printf '```bash\necho ok\n```\n'
} > "$HERM/skills/herm-command/SKILL.md"
{
  printf -- '---\n'
  printf 'name: ok-skill\n'
  printf 'description: Use when the hermetic no-arg run needs a clean skill surface.\n'
  printf -- '---\n'
} > "$HERM/skills/ok-skill/SKILL.md"
{
  printf -- '---\n'
  printf 'name: herm-agent\n'
  printf 'description: hermetic agent target\n'
  printf 'tools: read\n'
  printf 'model: sonnet\n'
  printf 'effort: low\n'
  printf -- '---\n'
} > "$HERM/agents/herm-agent.md"
printf '#!/usr/bin/env bash\nprintf "ok\\n"\n' > "$HERM/tools/herm-helper.sh"
printf '#!/usr/bin/env bash\nif true\n  echo "unclosed"\n' > "$HERM/tools/fixtures/broken-test.sh"
# CDT-628-C1: the service directory is carved out of every discovery kind —
# a broken script planted under control-plane/ must never reach the output.
printf '#!/usr/bin/env bash\nif true\n  echo "unclosed"\n' > "$HERM/control-plane/broken.sh"
git -C "$HERM" init -b master -q
git -C "$HERM" add -A
git -C "$HERM" -c user.email=t@t.invalid -c user.name=t commit -qm init

OUT=$(cd "$HERM" && bash "$RUN" 2>&1)
RC=$?
expect_exit 0 "hermetic no-arg run"
expect_out "4 checked, 0 failed" "hermetic no-arg summary reports 4 checked 0 failed"
expect_not_out "FAIL " "hermetic no-arg run has no FAIL lines"
# W3-07: the clean skill descriptions carry no description warnings either.
expect_out ", 0 warnings" "hermetic no-arg run has no description warnings"
# Discovery sanity: the fixtures segment is excluded even when its script is broken.
expect_not_out "tools/fixtures" "hermetic run excludes fixtures-segment scripts"
# CDT-628-C1: the control-plane service segment is excluded the same way.
expect_not_out "control-plane" "hermetic run excludes the control-plane service segment"

# ---------------------------------------------------------------------------
# Case 3b (W3-07): description lint on user-invocable skills — WARN lines,
# warning-only (exit stays 0). A `user-invocable: false` skill never warns.
# ---------------------------------------------------------------------------
run_smoke "$FIX/warn-desc/skills/lead/SKILL.md" "$FIX/warn-desc/skills/ids/SKILL.md" "$FIX/warn-desc/skills/flagged/SKILL.md"
expect_exit 0 "description warnings do not fail the gate"
expect_out "WARN $FIX/warn-desc/skills/lead/SKILL.md: user-invocable skill description should lead with 'Use when …'" "missing Use-when lead warns"
expect_out "WARN $FIX/warn-desc/skills/ids/SKILL.md: description carries ticket/spec ids" "spec id in description warns"
expect_not_out "WARN $FIX/warn-desc/skills/flagged/SKILL.md" "flagged internal skill never warns"
expect_out "3 checked, 0 failed, 2 warnings" "warn summary counts warnings"

# ---------------------------------------------------------------------------
# Case 4: `bash template` opt-out is NOT a hole. A broken fence bare -> FAIL;
# the same fence tagged `bash template` -> PASS (syntax skipped); BUT the
# frontmatter check set still applies to a template-tagged file.
# ---------------------------------------------------------------------------
BROKEN_BODY='if true'$'\n''  echo "unclosed if with no fi"'

# 4a. bare ```bash with a broken body -> exit 1 (syntax enforced).
{
  printf -- '---\n'
  printf 'name: tmpl-probe\n'
  printf 'description: template opt-out probe\n'
  printf -- '---\n\n'
  printf '```bash\n%s\n```\n' "$BROKEN_BODY"
} > "$TMP/bare.md"
run_smoke "$TMP/bare.md"
expect_exit 1 "template probe: bare broken fence FAILs"
expect_out "bash fence at lines" "bare broken fence reason names the fence"

# 4b. same fence tagged ```bash template -> exit 0 (syntax skipped).
{
  printf -- '---\n'
  printf 'name: tmpl-probe\n'
  printf 'description: template opt-out probe\n'
  printf -- '---\n\n'
  printf '```bash template\n%s\n```\n' "$BROKEN_BODY"
} > "$TMP/tmpl.md"
run_smoke "$TMP/tmpl.md"
expect_exit 0 "template probe: tagged fence syntax skipped -> PASS"
expect_out "PASS $TMP/tmpl.md" "template-tagged file PASSes"

# 4c. template-tagged fence, but frontmatter missing `description` -> exit 1.
# The opt-out covers ONLY the fence syntax check; frontmatter is still enforced.
{
  printf -- '---\n'
  printf 'name: tmpl-probe\n'
  printf -- '---\n\n'
  printf '```bash template\n%s\n```\n' "$BROKEN_BODY"
} > "$TMP/tmpl-badfm.md"
run_smoke "$TMP/tmpl-badfm.md"
expect_exit 1 "template probe: frontmatter still enforced on template file"
expect_out "frontmatter" "template file frontmatter defect still FAILs"
expect_out "description" "template file names the missing description field"

# ---------------------------------------------------------------------------
# Case 5: usage error -> exit 64. Two shapes per SPEC-030: an invalid flag, and
# an explicit target list where every named path is missing/unreadable.
# ---------------------------------------------------------------------------
run_smoke --no-such-flag
expect_exit 64 "usage error: invalid flag"

run_smoke "$TMP/does-not-exist-a.md" "$TMP/does-not-exist-b.md"
expect_exit 64 "usage error: all target paths missing"

# ---------------------------------------------------------------------------
# Case 6: determinism — two consecutive no-arg runs produce identical output.
# ---------------------------------------------------------------------------
(cd "$HERM" && bash "$RUN") > "$TMP/run1.txt" 2>/dev/null
(cd "$HERM" && bash "$RUN") > "$TMP/run2.txt" 2>/dev/null
if diff -q "$TMP/run1.txt" "$TMP/run2.txt" >/dev/null 2>&1; then
  pass
else
  OUT=$(diff "$TMP/run1.txt" "$TMP/run2.txt" | head -20)
  fail "determinism: two no-arg runs differ"
fi


# ---------------------------------------------------------------------------
# Case 7: agent fixtures (SPEC-030 Check set — Agent). Clean + block-sequence
# `tools` -> PASS; missing `effort` and out-of-domain `model` -> FAIL naming
# the field/value.
# ---------------------------------------------------------------------------
run_smoke "$FIX/agents/clean.md"
expect_exit 0 "agent clean"
expect_out "PASS $FIX/agents/clean.md" "agent clean PASSes"

run_smoke "$FIX/agents/block-list.md"
expect_exit 0 "agent block-list tools"
expect_out "PASS $FIX/agents/block-list.md" "agent block-sequence tools PASSes"

run_smoke "$FIX/agents/missing-effort.md"
expect_exit 1 "agent missing effort"
expect_out "FAIL" "agent missing effort emits FAIL"
# Assert the actual reason text, not just the substring "effort" -- the
# fixture path itself contains "effort" (missing-effort.md), so a bare
# `expect_out "effort"` would pass even if the reason said nothing about it.
expect_out "missing \`effort\`" "agent missing-effort reason names the missing field"

run_smoke "$FIX/agents/bad-model.md"
expect_exit 1 "agent bad model"
expect_out "FAIL" "agent bad model emits FAIL"
expect_out "gpt-4" "agent bad-model reason names the bad value"

# ---------------------------------------------------------------------------
# Case 8: broken githook and broken test-script fixtures -> FAIL naming the
# file, exit 1.
# ---------------------------------------------------------------------------
run_smoke "$FIX/githooks/pre-commit"
expect_exit 1 "broken githook"
expect_out "FAIL $FIX/githooks/pre-commit" "broken githook names the file"
expect_out "bash -n" "broken githook reason cites bash -n"

run_smoke "$FIX/bad-test/broken-test.sh"
expect_exit 1 "broken test script"
expect_out "FAIL $FIX/bad-test/broken-test.sh" "broken test script names the file"
expect_out "bash -n" "broken test script reason cites bash -n"

# ---------------------------------------------------------------------------
# Case 9: no-arg `--root` discovery of the new kinds on a mktemp tree that is
# NOT a git repo (walk fallback). Holds a broken agent, a broken githook, a
# broken `*-test.sh`, a broken sub-doc fence, and a broken test script under a
# `fixtures/` segment that must never surface in the output.
# ---------------------------------------------------------------------------
ROOT9="$TMP/root9"
mkdir -p "$ROOT9/agents" "$ROOT9/githooks" "$ROOT9/skills/a/steps" "$ROOT9/skills/a/fixtures"

{
  printf -- '---\n'
  printf 'name: root9-bad-agent\n'
  printf 'description: broken agent for --root discovery\n'
  printf 'tools: Read\n'
  printf 'model: sonnet\n'
  printf -- '---\n'
} > "$ROOT9/agents/x.md"  # missing `effort` -> FAIL

{
  printf '#!/usr/bin/env bash\n'
  printf 'set -euo pipefail\n'
  printf 'if true\n'
  printf '  echo "unclosed"\n'
} > "$ROOT9/githooks/pre-commit"  # fails bash -n -> FAIL

{
  printf '#!/usr/bin/env bash\n'
  printf 'if true\n'
  printf '  echo "unclosed"\n'
} > "$ROOT9/skills/a/b-test.sh"  # fails bash -n -> FAIL

{
  printf '# doc\n\n'
  printf '```bash\n'
  printf 'if true\n'
  printf '  echo "unclosed"\n'
  printf '```\n'
} > "$ROOT9/skills/a/steps/doc.md"  # broken sub-doc fence -> FAIL

{
  printf '#!/usr/bin/env bash\n'
  printf 'if true\n'
  printf '  echo "unclosed"\n'
} > "$ROOT9/skills/a/fixtures/ok-test.sh"  # under a `fixtures` segment -> excluded

run_smoke --root "$ROOT9"
expect_exit 1 "root9 --root discovery"
expect_out "root9/agents/x.md" "root9 broken agent FAILs"
expect_out "effort" "root9 broken agent names effort"
expect_out "root9/githooks/pre-commit" "root9 broken githook FAILs"
expect_out "root9/skills/a/b-test.sh" "root9 broken test script FAILs"
expect_out "root9/skills/a/steps/doc.md" "root9 broken sub-doc fence FAILs"
expect_not_out "root9/skills/a/fixtures" "root9 excludes the fixtures-segment script"
FAIL_LINES=$(echo "$OUT" | grep -c '^FAIL ')
if [ "$FAIL_LINES" -eq 4 ]; then pass; else
  fail "root9 --root discovery: want 4 FAIL lines, got $FAIL_LINES"
fi

# ---------------------------------------------------------------------------
# Case 10: --invoke-flags MUST NOT invoke a test script or a githook even when
# its own text declares --help (SPEC-030 Check set — Script). Each fixture
# exits 1 if actually invoked with --help, so a PASS here proves the harness
# skipped invocation rather than merely tolerating a zero exit.
# ---------------------------------------------------------------------------
run_smoke --invoke-flags "$FIX/invoke-flags-guard/guard-test.sh"
expect_exit 0 "invoke-flags guard: test script not invoked"
expect_out "PASS $FIX/invoke-flags-guard/guard-test.sh" "invoke-flags guard: test script PASSes"

run_smoke --invoke-flags "$FIX/invoke-flags-guard/githooks/pre-push"
expect_exit 0 "invoke-flags guard: githook not invoked"
expect_out "PASS $FIX/invoke-flags-guard/githooks/pre-push" "invoke-flags guard: githook PASSes"

# ---------------------------------------------------------------------------
# Case 11: classify() MUST use a repo-relative path, not an absolute one. An
# ancestor directory that happens to be named `skills` (outside the target
# tree's own skills/ dir) must never leak into the shape classify() sees --
# it would otherwise misclassify a broken skills/<name>/SKILL.md as a
# frontmatter-exempt Sub-doc and silently pass a broken Surface (T1 review
# fix; CDT-708 re-keys the planted file from a command file onto the retired
# directory's FAIL row. Fixture paths build from $CMD vars, so the retired
# literal path never appears in this suite (SPEC-030 CDT-708 AC6 live scope).
ROOT11="$TMP/skills/repo"
CMD11="$ROOT11/commands"  # the retired root dir, planted to prove its FAIL row
mkdir -p "$CMD11" "$ROOT11/skills/broken"
{
  printf -- '---\n'
  printf 'name: retired-shape\n'
  printf 'description: valid frontmatter under the retired commands dir\n'
  printf -- '---\n'
} > "$CMD11/broken.md"
{
  printf -- '---\n'
  printf 'description: missing the name field\n'
  printf -- '---\n'
} > "$ROOT11/skills/broken/SKILL.md"  # missing `name` -> FAIL, if classified Surface

run_smoke --root "$ROOT11"
expect_exit 1 "skills-ancestor root: broken skill FAILs, retired dir FAILs"
expect_out "FAIL $ROOT11/skills/broken/SKILL.md" "skills-ancestor root: broken skill names the file"
expect_out "missing \`name\`" "skills-ancestor root: reason names the missing field"
expect_out "FAIL $CMD11:" "skills-ancestor root: the retired dir is a FAIL row"
expect_out "2 checked, 2 failed" "skills-ancestor root: the skill and the retired dir, both failures"

# ---------------------------------------------------------------------------
# Case 12 (CDT-708 AC7): a root retired `commands` directory is a FAIL row, in
# no-arg form and in the explicit form. The planted file itself is valid —
# only the shape fails.
# ---------------------------------------------------------------------------
HERM2=$(cd "$TMP" && mkdir -p herm2 && cd herm2 && pwd -P)/herm2
CMD12="$HERM2/commands"
mkdir -p "$CMD12" "$HERM2/skills/ok"
{
  printf -- '---\n'
  printf 'name: ghost-command\n'
  printf 'description: a valid file under the retired directory\n'
  printf -- '---\n'
} > "$CMD12/ghost.md"
{
  printf -- '---\n'
  printf 'name: ok\n'
  printf 'description: Use when case 12 needs a clean surface beside the FAIL row.\n'
  printf -- '---\n'
} > "$HERM2/skills/ok/SKILL.md"
OUT=$(cd "$HERM2" && bash "$RUN" 2>&1)
RC=$?
expect_exit 1 "retired commands dir: no-arg run exits 1"
expect_out "FAIL $CMD12:" "retired commands dir: FAIL row names the directory"
expect_out "root \`commands\` directory is retired (CDT-708)" "retired commands dir: reason names the retirement"
expect_not_out "PASS $CMD12/ghost.md" "retired commands dir: the .md files are never Surfaces"
expect_out "2 checked, 1 failed" "retired commands dir: one directory row, one pass"
run_smoke --root "$HERM2" "$CMD12/ghost.md"
expect_exit 1 "retired commands dir: explicit target exits 1"
expect_out "FAIL $CMD12/ghost.md: root \`commands\` directory is retired (CDT-708)" "retired commands dir: explicit target FAILs with the same reason"

# ---------------------------------------------------------------------------
# Case 13 (CDT-708 AC7): a user-invocable skills/<name>/SKILL.md with a
# present-but-empty argument-hint is a FAIL. A missing key is not an empty
# one (the 9 pre-existing unflagged skills ship without it — plan ruling R1),
# and a flagged skill is never the FAILing shape.
# ---------------------------------------------------------------------------
AH="$TMP/ahint"
mkdir -p "$AH/skills/empty-hint" "$AH/skills/no-hint" "$AH/skills/flagged"
{
  printf -- '---\n'
  printf 'name: empty-hint\n'
  printf 'description: Use when the AC7 empty-hint bite is planted.\n'
  printf 'argument-hint:\n'
  printf -- '---\n'
} > "$AH/skills/empty-hint/SKILL.md"
{
  printf -- '---\n'
  printf 'name: no-hint\n'
  printf 'description: Use when a pre-existing unflagged skill ships without the key.\n'
  printf -- '---\n'
} > "$AH/skills/no-hint/SKILL.md"
{
  printf -- '---\n'
  printf 'name: flagged\n'
  printf 'description: internal engine\n'
  printf 'user-invocable: false\n'
  printf 'argument-hint:\n'
  printf -- '---\n'
} > "$AH/skills/flagged/SKILL.md"
run_smoke --root "$AH"
expect_exit 1 "empty argument-hint: FAILs the gate"
expect_out "FAIL $AH/skills/empty-hint/SKILL.md: frontmatter \`argument-hint\` is empty" "empty hint names the file and field"
expect_out "PASS $AH/skills/no-hint/SKILL.md" "a missing argument-hint key stays PASS"
expect_out "PASS $AH/skills/flagged/SKILL.md" "a flagged skill's empty hint stays PASS"
expect_out "3 checked, 1 failed" "empty hint: exactly one target fails"

# ---------------------------------------------------------------------------
echo "---"
echo "smoke bite-test: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
