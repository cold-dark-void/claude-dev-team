#!/usr/bin/env bash
#
# model-map/test.sh — SPEC-037 bite-tests for resolve-model.sh (CDT-222 / CDT-227)
#
# Machine-check: bash skills/model-map/test.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
RESOLVE="$SCRIPT_DIR/resolve-model.sh"

PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

TMP=$(mktemp -d "${TMPDIR:-/tmp}/model-map-test.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

git init -b master -q "$TMP" || { echo "FAIL: git init" >&2; exit 1; }
cd "$TMP" || { echo "FAIL: cd $TMP" >&2; exit 1; }

OUTF="$TMP/stdout.txt"
ERRF="$TMP/stderr.txt"
MAP=".claude/dev-team/models.local.json"
REPO_MAP=".claude/dev-team/models.json"
FAKE_HOME="$TMP/home"
GLOBAL_MAP="$FAKE_HOME/.claude/dev-team/models.json"
mkdir -p "$FAKE_HOME"

run() {
  RC=0
  : >"$OUTF"
  : >"$ERRF"
  env HOME="$FAKE_HOME" bash "$RESOLVE" "$@" >"$OUTF" 2>"$ERRF" || RC=$?
}

# Compare via $(cat): callers use MODEL=$(bash resolve-model.sh …).
# Empty and a lone trailing newline are equivalent (SPEC-037 SHOULD).
check() {
  local id=$1 want_rc=$2 want_out=$3 want_err=${4-}
  local got_out got_err ok=1
  got_out=$(cat "$OUTF")
  got_err=$(cat "$ERRF")
  [ "$RC" -eq "$want_rc" ] || ok=0
  [ "$got_out" = "$want_out" ] || ok=0
  if [ -z "$want_err" ]; then
    [ -z "$got_err" ] || ok=0
  else
    printf '%s\n' "$got_err" | grep -F -q -- "$want_err" || ok=0
  fi
  if [ "$ok" -eq 1 ]; then
    pass "$id"
  else
    fail "$id rc=$RC (want $want_rc) out='$got_out' (want '$want_out') err='$got_err' (need '$want_err')"
  fi
}

write_map() {
  mkdir -p .claude/dev-team
  cat >"$MAP"
}

write_repo() {
  mkdir -p .claude/dev-team
  cat >"$REPO_MAP"
}

write_global() {
  mkdir -p "$(dirname "$GLOBAL_MAP")"
  cat >"$GLOBAL_MAP"
}

rm_map() {
  rm -rf .claude
}

clear_layers() {
  rm -f "$MAP" "$REPO_MAP"
  rm -rf "$FAKE_HOME/.claude"
}

NOJQ_BIN="$TMP/nojq-bin"
mkdir -p "$NOJQ_BIN"
BASH_ABS=$(command -v bash)
for c in bash git dirname pwd; do
  p=$(command -v "$c" 2>/dev/null) || continue
  ln -sf "$p" "$NOJQ_BIN/$(basename "$p")"
done

# =============================================================================
# AC8 / M5 — missing argv → 64 + usage
# =============================================================================
run
check "AC8" 64 "" "usage: resolve-model.sh <agent>"

# =============================================================================
# AC3a / M3 + AC14 / M10 — absent file: empty, no warn, no create
# =============================================================================
rm_map
run pm
check "AC3a" 0 "" ""
if [ ! -e "$TMP/.claude" ] && [ ! -e "$FAKE_HOME/.claude" ]; then
  pass "AC14"
else
  fail "AC14 created path under $TMP/.claude or $FAKE_HOME/.claude"
fi

# =============================================================================
# AC3b / M3 — empty agents object
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{}}
EOF
run pm
check "AC3b" 0 "" ""

# =============================================================================
# AC4 / M4 — trim + stdout/stderr split
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"pm":" grok-4 "}}
EOF
run pm
check "AC4" 0 "grok-4" ""

# =============================================================================
# AC5 / M4 — partial map: listed emits; omitted empty, no warn
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"ic4":"grok-code-fast-1"}}
EOF
run ic4
check "AC5-ic4" 0 "grok-code-fast-1" ""
run pm
check "AC5-pm" 0 "" ""

# =============================================================================
# AC10 / M6 — unparseable JSON
# =============================================================================
write_map <<'EOF'
{
EOF
run pm
check "AC10-json" 0 "" "unparseable JSON"

# =============================================================================
# AC10 / M6 — agents not an object
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":[]}
EOF
run pm
check "AC10-type" 0 "" "not an object"

# =============================================================================
# AC10 / M6 — value null / empty string / number
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"pm":null}}
EOF
run pm
check "AC10-val-null" 0 "" "not a non-empty string"

write_map <<'EOF'
{"version":1,"agents":{"pm":""}}
EOF
run pm
check "AC10-val-empty" 0 "" "not a non-empty string"

write_map <<'EOF'
{"version":1,"agents":{"pm":1}}
EOF
run pm
check "AC10-val-num" 0 "" "not a non-empty string"

# =============================================================================
# AC10 / M6 — jq absent from PATH
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"pm":"grok-4"}}
EOF
RC=0
: >"$OUTF"
: >"$ERRF"
env HOME="$FAKE_HOME" PATH="$NOJQ_BIN" "$BASH_ABS" "$RESOLVE" pm >"$OUTF" 2>"$ERRF" || RC=$?
check "AC10-jq" 0 "" "jq not found"

# =============================================================================
# AC11 / M7 — unknown key warns; other keys still resolve
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"teh-lead":"nope","pm":"grok-4"}}
EOF
run pm
check "AC11" 0 "grok-4" "unknown agent key 'teh-lead' ignored"

# =============================================================================
# AC12 / M8 — distiller argv empty; key present still M7-warns
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"distiller":"haiku"}}
EOF
run distiller
check "AC12" 0 "" "unknown agent key 'distiller' ignored"

# =============================================================================
# AC12b / M8 — unknown argv agent
# =============================================================================
rm_map
run nope
check "AC12b" 0 "" "unknown agent 'nope'"

# =============================================================================
# rv-w3-24 — a model string with an embedded newline is rejected (old code
# printed it, producing multi-line stdout)
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"pm":"grok\n-4"}}
EOF
run pm
check "rv-w3-24-newline" 0 "" "contains whitespace or control characters"

# =============================================================================
# AC13 / M9 — qa emits + adversarial warn
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"qa":"cheap"}}
EOF
run qa
check "AC13" 0 "cheap" "override for adversarial role 'qa'"

# =============================================================================
# AC13b / M9 — council-judge emits + adversarial warn
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"council-judge":"x"}}
EOF
run "council-judge"
check "AC13b" 0 "x" "override for adversarial role 'council-judge'"

# =============================================================================
# AC15 / M11 — local + repo models.json; local wins; DEVTEAM_MODEL_* ignored
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"pm":"from-local"}}
EOF
write_repo <<'EOF'
{"version":1,"agents":{"pm":"from-repo"}}
EOF
RC=0
: >"$OUTF"
: >"$ERRF"
env HOME="$FAKE_HOME" DEVTEAM_MODEL_pm=from-env bash "$RESOLVE" pm >"$OUTF" 2>"$ERRF" || RC=$?
check "AC15" 0 "from-local" ""

# =============================================================================
# AC1 / M1 — worktree/subdir copy ignored; git-common-dir MROOT wins
# =============================================================================
write_map <<'EOF'
{"version":1,"agents":{"pm":"from-mroot"}}
EOF
mkdir -p "$TMP/wt/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":"from-wt"}}' >"$TMP/wt/.claude/dev-team/models.local.json"
cd "$TMP/wt" || { fail "AC1 cd wt"; cd "$TMP"; }
run pm
cd "$TMP" || true
check "AC1" 0 "from-mroot" ""

# =============================================================================
# C2 / M11 — local beats repo beats global
# =============================================================================
clear_layers
write_map <<'EOF'
{"version":1,"agents":{"pm":"from-local"}}
EOF
write_repo <<'EOF'
{"version":1,"agents":{"pm":"from-repo"}}
EOF
write_global <<'EOF'
{"version":1,"agents":{"pm":"from-global"}}
EOF
run pm
check "C2-prec-local" 0 "from-local" ""
rm -f "$MAP"
run pm
check "C2-prec-repo" 0 "from-repo" ""
rm -f "$REPO_MAP"
run pm
check "C2-prec-global" 0 "from-global" ""

# =============================================================================
# C2 / M11 — partial maps compose (pm local, ic4 repo, qa global)
# =============================================================================
clear_layers
write_map <<'EOF'
{"version":1,"agents":{"pm":"local-pm"}}
EOF
write_repo <<'EOF'
{"version":1,"agents":{"ic4":"repo-ic4"}}
EOF
write_global <<'EOF'
{"version":1,"agents":{"qa":"global-qa"}}
EOF
run pm
check "C2-partial-pm" 0 "local-pm" ""
run ic4
check "C2-partial-ic4" 0 "repo-ic4" ""
run qa
check "C2-partial-qa" 0 "global-qa" "override for adversarial role 'qa'"

# =============================================================================
# C2 / M11 — bad local value falls through to repo
# =============================================================================
clear_layers
write_map <<'EOF'
{"version":1,"agents":{"pm":null}}
EOF
write_repo <<'EOF'
{"version":1,"agents":{"pm":"from-repo"}}
EOF
run pm
check "C2-bad-local-null" 0 "from-repo" "not a non-empty string"

write_map <<'EOF'
{"version":1,"agents":{"pm":""}}
EOF
run pm
check "C2-bad-local-empty" 0 "from-repo" "not a non-empty string"

# =============================================================================
# C2 / M11 — unparseable local + good repo
# =============================================================================
clear_layers
write_map <<'EOF'
{
EOF
write_repo <<'EOF'
{"version":1,"agents":{"pm":"from-repo"}}
EOF
run pm
check "C2-unparseable-local" 0 "from-repo" "unparseable JSON"

# =============================================================================
# C2 / M11 — absent local, present repo; env ignored
# =============================================================================
clear_layers
write_repo <<'EOF'
{"version":1,"agents":{"pm":"from-repo"}}
EOF
RC=0
: >"$OUTF"
: >"$ERRF"
env HOME="$FAKE_HOME" DEVTEAM_MODEL_pm=from-env bash "$RESOLVE" pm >"$OUTF" 2>"$ERRF" || RC=$?
check "C2-absent-local-repo" 0 "from-repo" ""

# =============================================================================
# M36 (SPEC-039) — mappable-names.sh: single source of the mappable set
# =============================================================================
HELPER="$SCRIPT_DIR/mappable-names.sh"
run_helper() {
  RC=0
  : >"$OUTF"
  : >"$ERRF"
  bash "$HELPER" "$@" >"$OUTF" 2>"$ERRF" || RC=$?
}

run_helper --is advisor
check "M36-helper-is-advisor" 0 "" ""

run_helper --is council-scribe
check "M36-helper-is-council-scribe" 0 "" ""

run_helper --is pm
check "M36-helper-is-pm" 0 "" ""

run_helper --is distiller
check "M36-helper-is-distiller-refused" 1 "" ""

run_helper --is not-an-agent
check "M36-helper-is-unknown-refused" 1 "" ""

run_helper --is
check "M36-helper-is-missing-arg" 64 "" "usage: mappable-names.sh --is <name>"

run_helper --list
LIST_OUT=$(cat "$OUTF")
if [ "$(printf '%s\n' "$LIST_OUT" | grep -c .)" = "12" ] \
  && printf '%s\n' "$LIST_OUT" | grep -qx advisor \
  && printf '%s\n' "$LIST_OUT" | grep -qx council-scribe \
  && ! printf '%s\n' "$LIST_OUT" | grep -qx distiller \
  && ! printf '%s\n' "$LIST_OUT" | grep -qx project-init; then
  pass "M36-helper-list-12-no-internals"
else
  fail "M36-helper-list-12-no-internals: got '$LIST_OUT'"
fi

run_helper --internal-empty
INT_OUT=$(cat "$OUTF")
if [ "$INT_OUT" = "distiller
project-init" ]; then
  pass "M36-helper-internal-empty"
else
  fail "M36-helper-internal-empty: got '$INT_OUT'"
fi

# =============================================================================
# M36 (SPEC-039) — resolve-model.sh --mapped explicit-mapped probe
# =============================================================================
clear_layers
run --mapped advisor
check "M36-mapped-no-layers" 0 "unmapped" ""

write_map <<'EOF'
{"version":1,"agents":{"advisor":"mapped-model"}}
EOF
run --mapped advisor
check "M36-mapped-local" 0 "mapped" ""

rm_map
write_repo <<'EOF'
{"version":1,"agents":{"advisor":"repo-model"}}
EOF
run --mapped advisor
check "M36-mapped-repo" 0 "mapped" ""

# council-scribe joins the mappable set (CDT-654): a carried key is mapped,
# mirroring the advisor cases above.
write_map <<'EOF'
{"version":1,"agents":{"council-scribe":"scribe-model"}}
EOF
run --mapped council-scribe
check "M36-mapped-scribe-local" 0 "mapped" ""

rm_map
write_repo <<'EOF'
{"version":1,"agents":{"council-scribe":"repo-scribe"}}
EOF
run --mapped council-scribe
check "M36-mapped-scribe-repo" 0 "mapped" ""

# Internals are always unmapped; unknown agents too.
run --mapped distiller
check "M36-mapped-internal-unmapped" 0 "unmapped" ""

run --mapped not-an-agent
check "M36-mapped-unknown-unmapped" 0 "unmapped" ""

# An explicit but invalid value is not a mapping.
clear_layers
write_map <<'EOF'
{"version":1,"agents":{"advisor":""}}
EOF
run --mapped advisor
check "M36-mapped-invalid-unmapped" 0 "unmapped" "not a non-empty string"

# =============================================================================
# CDT-573 M2/M31 — forward-compat: a top-level concurrency key is ignored by
# the named-roster model path (valid AND invalid stored caps)
# =============================================================================
clear_layers
write_map <<'EOF'
{"version":1,"agents":{"ic4":"haiku"},"concurrency":4}
EOF
run ic4
check "M2-fc-concurrency-valid" 0 "haiku" ""
run --effort ic4
check "M2-fc-concurrency-effort" 0 "" ""

clear_layers
write_map <<'EOF'
{"version":1,"agents":{"ic4":"haiku"},"concurrency":"2"}
EOF
run ic4
check "M2-fc-concurrency-badstring" 0 "haiku" ""

write_map <<'EOF'
{"version":1,"agents":{"ic4":"haiku"},"concurrency":0}
EOF
run ic4
check "M2-fc-concurrency-zero" 0 "haiku" ""

write_map <<'EOF'
{"version":1,"agents":{"ic4":"haiku"},"effort":{"ic4":"high"},"concurrency":true}
EOF
run ic4
check "M2-fc-concurrency-bool-model" 0 "haiku" ""
run --effort ic4
check "M2-fc-concurrency-bool-effort" 0 "high" ""

# trailing --concurrency on the agent path is extra argv (M31): model emit, not cap emit
write_map <<'EOF'
{"version":1,"agents":{"ic4":"haiku"},"concurrency":4}
EOF
run ic4 --concurrency
check "M2-fc-agent-then-flag" 0 "haiku" ""

# =============================================================================
# CDT-711 — omp host adaptation + omp-host fact set (AC1/AC3/AC5/AC6):
# static grep of committed docs, no host calls.
# =============================================================================
SKILL_DOC="$SCRIPT_DIR/SKILL.md"
OMPHOST_DOC="$SCRIPT_DIR/../../docs/internal/omp-host.md"

docgrep() {
  # docgrep <id> <file> <needle> — the needle must appear in the doc.
  local id=$1 f=$2 needle=$3
  if [ ! -f "$f" ]; then
    fail "$id missing $f"
  elif grep -qF -- "$needle" "$f"; then
    pass "$id"
  else
    fail "$id '$f' lacks: $needle"
  fi
}

docgrep "CDT711-omp-heading" "$SKILL_DOC" "## omp host adaptation"
docgrep "CDT711-omp-seam" "$SKILL_DOC" "task.agentModelOverrides"
docgrep "CDT711-omp-effort-seam" "$SKILL_DOC" 'agent://<id>/effort'
docgrep "CDT711-omp-slug-check" "$SKILL_DOC" 'slug-grammar.sh'
docgrep "CDT711-omp-slug-check-argv" "$SKILL_DOC" '--check "$MODEL"'
docgrep "CDT711-omp-snapshot" "$SKILL_DOC" 'Snapshot the pre-existing record'
docgrep "CDT711-omp-restore" "$SKILL_DOC" 'restore the snapshot at run end'
docgrep "CDT711-facts-record" "$OMPHOST_DOC" 'agentModelOverrides'
docgrep "CDT711-facts-role-default" "$OMPHOST_DOC" 'modelRoles.default'
docgrep "CDT711-facts-effort-flag" "$OMPHOST_DOC" 'enableEffort'
docgrep "CDT711-facts-per-call" "$OMPHOST_DOC" 'perCallModel'

# =============================================================================
# Summary
# =============================================================================
echo ""
echo "PASS=$PASS FAIL=$FAIL"
if [ "$FAIL" -ne 0 ]; then
  exit 1
fi
exit 0
