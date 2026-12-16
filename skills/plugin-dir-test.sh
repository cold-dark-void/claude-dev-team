#!/usr/bin/env bash
# plugin-dir-test.sh — bite-tests for plugin-dir.sh (CDT-46-C3 Task 15 Phase A)
#
# Machine-check: bash skills/plugin-dir-test.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Critical: tilde-mapped sort path is load-bearing. Tests MUST prove the SORT
# path alone (no CLAUDE_PLUGIN_ROOT) picks final 1.0.0 over 1.0.0-pre.N.
# CDT-53-13: also greps the plugin tree for bare product `sort -V | tail` sites.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
LIB="$SCRIPT_DIR/plugin-dir.sh"
REPO_ROOT=$(cd "$SCRIPT_DIR/.." && pwd)

PASS=0
FAIL=0

# shellcheck source=tests/lib/assert.sh
. "$SCRIPT_DIR/../tests/lib/assert.sh"

# Track failing labels so a CI tail window (20 lines) shows every failing
# check name, not just the PASS/FAIL counters. The shared assert helpers are
# wrapped, not replaced: the original definitions are kept verbatim under
# _pdt_orig_<fn> and the wrapper only records the label ($1) when FAIL moves.
# Additive only: assert output, counters and rcs are unchanged.
FAILED_LABELS=""
_pdt_fail_label() { FAILED_LABELS="$FAILED_LABELS$1\n"; }
_pdt_wrap_assert() { # <fn> — copy the original under _pdt_orig_<fn>, then re-define <fn>
  local fn="$1" def
  def=$(declare -f "$fn") || return 0
  [ -n "$def" ] || return 0
  def=$(printf '%s\n' "$def" | sed "1s/^${fn}[[:space:]]*(/_pdt_orig_${fn}(/")
  eval "$def"
  eval "$fn"'() {
    local _pdt_before=$FAIL
    "_pdt_orig_'"$fn"'" "$@"
    if [ "$FAIL" -ne "$_pdt_before" ]; then _pdt_fail_label "$1"; fi
    return 0
  }'
}
_pdt_wrap_assert assert_eq
_pdt_wrap_assert assert_rc
_pdt_wrap_assert assert_contains
_pdt_wrap_assert assert_ne

# --- pipeline unit (no HOME, no env) ---
echo "== ver_pick pipeline =="
got=$(printf '1.0.0-pre.4\n1.0.0\n' | sed 's/-pre\./~pre./' | sort -V | tail -1 | sed 's/~pre\./-pre./')
assert_eq "pipeline final over pre" "$got" "1.0.0"

got=$(printf '1.0.0-pre.4\n1.0.0-pre.9\n' | sed 's/-pre\./~pre./' | sort -V | tail -1 | sed 's/~pre\./-pre./')
assert_eq "pipeline highest pre when no final" "$got" "1.0.0-pre.9"

got=$(printf '0.80.1\n1.0.0-pre.1\n' | sed 's/-pre\./~pre./' | sort -V | tail -1 | sed 's/~pre\./-pre./')
assert_eq "pipeline pre above older final" "$got" "1.0.0-pre.1"

bare=$(printf '1.0.0-pre.4\n1.0.0\n' | sort -V | tail -1)
assert_eq "hazard: bare sort -V prefers pre" "$bare" "1.0.0-pre.4"

# CDT-348: capability probe. Every ranker in this tree (plugin-dir.sh ver_pick,
# path_ver_pick, the canonical stanza, the hook bootstraps) relies on GNU
# coreutils version sort: `sort -V` for version order and the `~` (tilde) rule
# that ranks a `~pre.N` tag below its final release. A sort without those
# semantics (older BSD, busybox without -V) would rank versions wrongly and
# silently. Probe the host once so the failure names the cause.
echo "== sort -V capability probe (GNU coreutils version sort) =="
got=$(printf '1.0.9\n1.0.10\n' | sort -V | tail -1)
assert_eq "sort -V is a version sort (1.0.10 above 1.0.9)" "$got" "1.0.10"
got=$(printf '1.0.0\n1.0.0~pre.1\n' | sort -V | tail -1)
assert_eq "sort -V ranks a ~pre tag below its final release" "$got" "1.0.0"
if [ "$FAIL" -ne 0 ]; then
  echo "  hint: this host's sort lacks GNU version-sort semantics; SPEC-002 requires GNU coreutils sort -V" >&2
fi

# --- resolve: dev checkout ---
# CDT-82: prefer show-toplevel (worktree) so feat/* dogfood is not shadowed
# by the main checkout via git-common-dir (master may still be legacy handoff).
echo "== dev-checkout =="
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
out=$(bash "$LIB" file skills/plugin-dir.sh)
rc=$?
assert_rc "dev file rc" "$rc" 0
# WP 1-11: tier 1 accepts the checkout only if it passes the dev-team identity
# check (.claude-plugin/plugin.json holding the fixed string "name": "dev-team",
# one space, plus agents/pm.md). If this fails with a cache or marketplace path,
# suspect a plugin.json reformat (spacing or key order) before plugin-dir.sh.
assert_eq "dev file path (checkout must pass the dev-team identity check: plugin.json \"name\": \"dev-team\" + agents/pm.md)" "$out" "$WTROOT/skills/plugin-dir.sh"

# --- resolve: synthetic cache, NO CLAUDE_PLUGIN_ROOT (sort path alone) ---
echo "== cache sort path (no CLAUDE_PLUGIN_ROOT) =="
TMP=$(mktemp -d "${TMPDIR:-/tmp}/pdh-test.XXXXXX")
# Logical canonical spelling (cd+pwd): a trailing-slash TMPDIR leaves "//" in
# mktemp output, while the stanza's branch-1 emits `pwd` (logical, collapsed) —
# fixture path literals must be in that same spelling to compare equal.
TMP=$(CDPATH= cd -- "$TMP" && pwd)
# CDT-534 Q6: under the parallel runner $TMP nests inside the worker clone, so
# plugin-dir.sh's show-toplevel tier would win from every $TMP cwd; ceiling git
# discovery at $TMP so the synthetic-HOME tiers under test are the ones taken.
export GIT_CEILING_DIRECTORIES="$TMP"
if [ -z "${TMP:-}" ] || [ ! -d "$TMP" ]; then
  echo "FATAL: mktemp -d failed — refusing to run (every rm -rf below is anchored on \$TMP)" >&2
  exit 70
fi
trap 'rm -rf "$TMP"' EXIT

# Every destructive path in this harness must be inside $TMP. Never rm a bare
# "$VAR/..." — an empty VAR turns "$VAR/home" into /home (CDT-232).
rm_under_tmp() {
  local target="$1"
  case "$target" in
    "$TMP"/*) ;;
    *) echo "FATAL: refusing rm -rf outside \$TMP: [$target]" >&2; exit 70 ;;
  esac
  rm -rf "$target"
}

# WP 1-11 (CDT-265): the cwd tiers accept a root only when it IS the dev-team
# plugin: `.claude-plugin/plugin.json` naming `"name": "dev-team"` (one space,
# the shipped spelling; the identity check is a fixed-string grep) and
# `agents/pm.md`. A cwd fixture that stands in for a dev checkout needs both.
# mk_plugin_identity <dir> [name] [with-pm: 1|0] — defaults: dev-team, 1.
mk_plugin_identity() {
  local dir="$1" name="${2:-dev-team}" with_pm="${3:-1}"
  mkdir -p "$dir/.claude-plugin" "$dir/agents"
  printf '{\n  "name": "%s",\n  "version": "0.0.1"\n}\n' "$name" > "$dir/.claude-plugin/plugin.json"
  if [ "$with_pm" = "1" ]; then
    : > "$dir/agents/pm.md"
  fi
}

# Foreign cwd so tier-1 (dev MROOT) cannot match the probe relpath.
FOREIGN="$TMP/foreign"
mkdir -p "$FOREIGN"

# CDT-232: prove branch 1 (cwd dev checkout) is bypassed, not just assumed.
if [ -f "$FOREIGN/skills/plugin-dir.sh" ]; then
  FAIL=$((FAIL + 1)); echo "  FAIL branch-1 not bypassed: dev checkout visible at \$FOREIGN"; _pdt_fail_label "branch-1 not bypassed"
else
  PASS=$((PASS + 1)); echo "  ok  branch 1 (cwd dev checkout) is bypassed"
fi

# Synthetic HOME cache: both final and pre under the marketplace slug.
CACHE_ROOT="$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team"
PROBE="skills/.pdh-sort-probe"
for VER in 1.0.0-pre.4 1.0.0 0.99.0; do
  mkdir -p "$CACHE_ROOT/$VER/skills"
  printf 'probe-%s\n' "$VER" > "$CACHE_ROOT/$VER/$PROBE"
done

# Unset CLAUDE_PLUGIN_ROOT explicitly; override HOME only.
unset CLAUDE_PLUGIN_ROOT || true
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file "$PROBE"
)
rc=$?
assert_rc "cache final-over-pre rc" "$rc" 0
assert_contains "cache final-over-pre path has /1.0.0/" "$out" "/1.0.0/"
if printf '%s' "$out" | grep -qF '1.0.0-pre'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL cache final-over-pre must not pick pre: [$out]"
  _pdt_fail_label "cache final-over-pre must not pick pre"
else
  PASS=$((PASS + 1))
  echo "  ok  cache final-over-pre not a pre path"
fi
assert_eq "cache final-over-pre content" "$(cat "$out")" "probe-1.0.0"

# Pre-only: highest pre wins when no final present.
rm_under_tmp "$CACHE_ROOT/1.0.0"
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file "$PROBE"
)
rc=$?
assert_rc "cache pre-only rc" "$rc" 0
assert_contains "cache pre-only path" "$out" "/1.0.0-pre.4/"

# Not found
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/no-such-file-xyz 2>/dev/null
)
rc=$?
assert_rc "not-found rc" "$rc" 3
assert_eq "not-found stdout empty" "$out" ""

# Slug defined once
slug_count=$(grep -cF 'cold-dark-void' "$LIB" || true)
assert_eq "slug literal once" "$slug_count" "1"

# Bootstrap stanza sort path (inline, no env) — same pipeline as SPEC-002
echo "== bootstrap stanza sort path =="
mkdir -p "$CACHE_ROOT/1.0.0/skills" "$CACHE_ROOT/1.0.0-pre.9/skills"
: > "$CACHE_ROOT/1.0.0/skills/plugin-dir.sh"
: > "$CACHE_ROOT/1.0.0-pre.9/skills/plugin-dir.sh"

# CDT-232: execute SPEC-002's canonical text, never a hand-copy. Two quoting
# layers (shell + bash -c) are what let the old re-quoted copy drift silently,
# and SPEC-021 C5 exempts this file, so no gate covered it.
SPEC002="$REPO_ROOT/specs/core/SPEC-002-plugin-infrastructure.md"
STANZA_SH="$TMP/canonical-stanza.sh"
awk '
  /^#{1,6}[[:space:]]+Locating `?plugin-dir\.sh`? itself[[:space:]]*$/ { h=1; next }
  h && /^```bash$/ { c=1; next }
  c && /^```$/ { exit }
  c { print }
' "$SPEC002" > "$STANZA_SH"
printf 'printf %s\\\\n "$PDH"\n' '%s' >> "$STANZA_SH"

# Vacuity guard — mirrors SPEC-021 C5's VACUOUS rule. A missing or unparseable
# canonical block must fail loudly, never silently pass.
canon_n=$(grep -c '^PDH=\$( {' "$STANZA_SH" || true)
if [ "$canon_n" != "1" ]; then
  FAIL=$((FAIL + 1))
  echo "  FAIL canonical stanza not extractable from SPEC-002 (found $canon_n PDH lines)"
  echo
  echo "PASS=$PASS FAIL=$FAIL"
  exit 1
fi
PASS=$((PASS + 1))
echo "  ok  canonical stanza extracted from SPEC-002 (1 PDH line)"

pdh=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH"
)
assert_contains "stanza picks final PDH" "$pdh" "/1.0.0"
if printf '%s' "$pdh" | grep -qF '1.0.0-pre'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL stanza must not pick pre: [$pdh]"
  _pdt_fail_label "stanza must not pick pre"
else
  PASS=$((PASS + 1))
  echo "  ok  stanza not a pre path"
fi

# --- CDT-82: same-version marketplace STM vs cache legacy ---
echo "== CDT-82 same-version STM over legacy cache =="
# Fresh HOME so leftover 1.0.0-pre dirs do not interfere.
rm_under_tmp "$TMP/home"
CACHE_ROOT="$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team"
MP_ROOT="$TMP/home/.claude/plugins/marketplaces/cold-dark-void"
mkdir -p "$CACHE_ROOT/1.0.3/skills/handoff" "$CACHE_ROOT/1.0.3/.claude-plugin"
mkdir -p "$MP_ROOT/skills/handoff" "$MP_ROOT/.claude-plugin" "$MP_ROOT/agents" "$MP_ROOT/skills"

# Marketplace signature files (slug-free bootstrap discovery).
: > "$MP_ROOT/skills/plugin-dir.sh"
: > "$MP_ROOT/agents/pm.md"
printf '%s\n' '{
  "name": "dev-team",
  "version": "1.0.3"
}' > "$MP_ROOT/.claude-plugin/plugin.json"
printf '%s\n' '{"name":"dev-team","version":"1.0.3"}' > "$CACHE_ROOT/1.0.3/.claude-plugin/plugin.json"

# Legacy cache: --sections only (five-extractor).
cat > "$CACHE_ROOT/1.0.3/skills/handoff/prepass.sh" <<'LEG'
#!/usr/bin/env bash
# prepass.sh finalize --uuid <u> --sections <dir>
case "$1" in
  --sections) ;;
esac
LEG
# Marketplace STM: --events (CDT-79).
cat > "$MP_ROOT/skills/handoff/prepass.sh" <<'STM'
#!/usr/bin/env bash
# prepass.sh finalize --uuid <u> --events <dir|file>
case "$1" in
  --events) ;;
esac
STM
# Mirror probe into both so file resolve can hit either.
printf 'legacy\n' > "$CACHE_ROOT/1.0.3/skills/handoff/prepass.sh.tag"
printf 'stm\n' > "$MP_ROOT/skills/handoff/prepass.sh.tag"
# Also need plugin-dir.sh under cache for bootstrap cache tier.
mkdir -p "$CACHE_ROOT/1.0.3/skills"
: > "$CACHE_ROOT/1.0.3/skills/plugin-dir.sh"

out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/handoff/prepass.sh 2>"$TMP/stderr-shadow"
)
rc=$?
assert_rc "CDT-82 same-ver prefer STM rc" "$rc" 0
assert_contains "CDT-82 path is marketplace" "$out" "/marketplaces/cold-dark-void/"
if printf '%s' "$out" | grep -qF '/cache/'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL CDT-82 must not pick cache: [$out]"
  _pdt_fail_label "CDT-82 must not pick cache"
else
  PASS=$((PASS + 1))
  echo "  ok  CDT-82 not a cache path"
fi
assert_contains "CDT-82 stderr names shadow" "$(cat "$TMP/stderr-shadow")" "same-version shadow"
if grep -q -- '--events' "$out" && ! grep -q -- '--sections' "$out"; then
  PASS=$((PASS + 1))
  echo "  ok  CDT-82 content is STM file"
else
  FAIL=$((FAIL + 1))
  echo "  FAIL CDT-82 content is STM file: $(head -3 "$out" | tr '\n' ' ')"
  _pdt_fail_label "CDT-82 content is STM file"
fi

# verify subcommand: marketplace STM → OK
v_out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" verify 2>/dev/null
)
v_rc=$?
assert_rc "CDT-82 verify STM rc" "$v_rc" 0
assert_contains "CDT-82 verify marker stm" "$v_out" "stm_marker=stm"
assert_contains "CDT-82 verify OK STM" "$v_out" "OK STM"

# Force path: CLAUDE_PLUGIN_ROOT wins even if it is the legacy cache (operator choice).
out=$(
  cd "$FOREIGN" &&
  env CLAUDE_PLUGIN_ROOT="$CACHE_ROOT/1.0.3" HOME="$TMP/home" bash "$LIB" file skills/handoff/prepass.sh 2>/dev/null
)
rc=$?
assert_rc "CDT-82 force root rc" "$rc" 0
assert_contains "CDT-82 force uses cache root" "$out" "/cache/cold-dark-void/dev-team/1.0.3/"

# Bootstrap stanza prefers marketplace over same-version cache.
pdh=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH"
)
assert_contains "CDT-82 stanza marketplace" "$pdh" "/marketplaces/cold-dark-void"

# Higher cache version still beats older marketplace (not a same-version shadow).
mkdir -p "$CACHE_ROOT/1.0.4/skills/handoff" "$CACHE_ROOT/1.0.4/.claude-plugin" "$CACHE_ROOT/1.0.4/skills"
printf '%s\n' '{"name":"dev-team","version":"1.0.4"}' > "$CACHE_ROOT/1.0.4/.claude-plugin/plugin.json"
cat > "$CACHE_ROOT/1.0.4/skills/handoff/prepass.sh" <<'C14'
#!/usr/bin/env bash
# 1.0.4 cache also STM
# --events
C14
: > "$CACHE_ROOT/1.0.4/skills/plugin-dir.sh"
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/handoff/prepass.sh 2>/dev/null
)
rc=$?
assert_rc "CDT-82 higher cache wins rc" "$rc" 0
assert_contains "CDT-82 higher cache path" "$out" "/1.0.4/"

# verify fails when only legacy cache is visible (no marketplace STM) — soft WARN OK
rm_under_tmp "$TMP/home/.claude/plugins/marketplaces"
rm_under_tmp "$CACHE_ROOT/1.0.4"
# leave 1.0.3 legacy only
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/handoff/prepass.sh 2>/dev/null
)
assert_contains "CDT-82 legacy-only path cache" "$out" "/1.0.3/"
v_out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" verify 2>/dev/null
)
v_rc=$?
assert_rc "CDT-82 verify legacy-only rc (warn, not fail)" "$v_rc" 0
assert_contains "CDT-82 verify legacy warn" "$v_out" "legacy"

# verify FAIL when marketplace STM exists but force picks legacy (operator can force;
# verify still reports resolved marker — force is intentional). Rebuild MP + force.
mkdir -p "$MP_ROOT/skills/handoff" "$MP_ROOT/.claude-plugin" "$MP_ROOT/agents" "$MP_ROOT/skills"
: > "$MP_ROOT/skills/plugin-dir.sh"
: > "$MP_ROOT/agents/pm.md"
printf '%s\n' '{
  "name": "dev-team",
  "version": "1.0.3"
}' > "$MP_ROOT/.claude-plugin/plugin.json"
cat > "$MP_ROOT/skills/handoff/prepass.sh" <<'STM'
#!/usr/bin/env bash
# --events
STM
# Without force, verify OK stm
v_rc=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" verify >/dev/null 2>&1
  echo $?
)
assert_eq "CDT-82 verify recovers STM" "$v_rc" "0"

# --- CDT-540: the marketplace tier requires the dev-team identity ---
echo "== CDT-540 marketplace identity gate =="
# A marketplace tree shipping the two signature files but naming another plugin
# must be skipped: the cache tier answers instead.
CDT540_HOME="$TMP/cdt540-home"
mkdir -p "$CDT540_HOME/.claude/plugins/cache/cold-dark-void/dev-team/1.0.0/skills"
: > "$CDT540_HOME/.claude/plugins/cache/cold-dark-void/dev-team/1.0.0/skills/plugin-dir.sh"
DECOY_MP="$CDT540_HOME/.claude/plugins/marketplaces/decoy-slug"
mkdir -p "$DECOY_MP/skills" "$DECOY_MP/agents"
: > "$DECOY_MP/skills/plugin-dir.sh"
mk_plugin_identity "$DECOY_MP" "other-plugin"
out=$(cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$CDT540_HOME" bash "$LIB" root 2>/dev/null)
assert_contains "CDT-540 decoy marketplace skipped, cache wins" "$out" "/cache/cold-dark-void/dev-team/1.0.0"
# Control: a marketplace root that passes the identity check wins over the cache
# (marketplace beats an older cache; CDT-82). 9.9.9 > the 1.0.0 cache above.
GOOD_MP="$CDT540_HOME/.claude/plugins/marketplaces/good-slug"
mkdir -p "$GOOD_MP/skills" "$GOOD_MP/agents" "$GOOD_MP/.claude-plugin"
: > "$GOOD_MP/skills/plugin-dir.sh"
: > "$GOOD_MP/agents/pm.md"
printf '%s\n' '{
  "name": "dev-team",
  "version": "9.9.9"
}' > "$GOOD_MP/.claude-plugin/plugin.json"
out=$(cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$CDT540_HOME" bash "$LIB" root 2>/dev/null)
assert_contains "CDT-540 identity-passing marketplace wins" "$out" "/marketplaces/good-slug"

# --- CDT-166: multi-slug / multi-path / stanza path_ver_pick ---
echo "== CDT-166 multi-slug path_ver_pick =="
# Fresh HOME: empty marketplace, two cache slugs where full-path sort -V loses.
rm_under_tmp "$TMP/home"
CACHE_BASE="$TMP/home/.claude/plugins/cache"
PROBE_MS="skills/.pdh-multislug-probe"
# zzz-wins-path: lower VER, wins naïve full-path sort -V (slug lexically high).
# aaa-loses-path: higher VER, loses naïve sort (slug lexically low).
mkdir -p "$CACHE_BASE/zzz-wins-path/dev-team/0.50.0/skills"
mkdir -p "$CACHE_BASE/aaa-loses-path/dev-team/2.0.0/skills"
printf 'probe-0.50.0\n' > "$CACHE_BASE/zzz-wins-path/dev-team/0.50.0/$PROBE_MS"
printf 'probe-2.0.0\n' > "$CACHE_BASE/aaa-loses-path/dev-team/2.0.0/$PROBE_MS"

# Hazard: naïve full-path tilde-map sort -V picks lower VER under zzz-*.
naive=$(
  find "$CACHE_BASE" -path "*/dev-team/*/$PROBE_MS" 2>/dev/null \
    | sed 's/-pre\./~pre./' | sort -V | tail -1 | sed 's/~pre\./-pre./'
)
assert_contains "hazard multi-slug full-path sort picks 0.50.0" "$naive" "/0.50.0/"

out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file "$PROBE_MS"
)
rc=$?
assert_rc "CDT-166 multi-slug rc" "$rc" 0
assert_contains "CDT-166 multi-slug path has /2.0.0/" "$out" "/2.0.0/"
if printf '%s' "$out" | grep -qF '/0.50.0/'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL CDT-166 multi-slug must not pick lower VER: [$out]"
  _pdt_fail_label "CDT-166 multi-slug must not pick lower VER"
else
  PASS=$((PASS + 1))
  echo "  ok  CDT-166 multi-slug not lower VER path"
fi
assert_eq "CDT-166 multi-slug content" "$(cat "$out")" "probe-2.0.0"

# AC-3: multi-path final vs pre across slugs
echo "== CDT-166 multi-path final-over-pre =="
rm_under_tmp "$TMP/home"
mkdir -p "$CACHE_BASE/slug-a/dev-team/1.0.0-pre.9/skills"
mkdir -p "$CACHE_BASE/slug-b/dev-team/1.0.0/skills"
PROBE_FP="skills/.pdh-finalpre-probe"
printf 'pre\n' > "$CACHE_BASE/slug-a/dev-team/1.0.0-pre.9/$PROBE_FP"
printf 'final\n' > "$CACHE_BASE/slug-b/dev-team/1.0.0/$PROBE_FP"
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file "$PROBE_FP"
)
rc=$?
assert_rc "CDT-166 multi-path final rc" "$rc" 0
assert_contains "CDT-166 multi-path path has /1.0.0/" "$out" "/1.0.0/"
if printf '%s' "$out" | grep -qF '1.0.0-pre'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL CDT-166 multi-path must not pick pre: [$out]"
  _pdt_fail_label "CDT-166 multi-path must not pick pre"
else
  PASS=$((PASS + 1))
  echo "  ok  CDT-166 multi-path not a pre path"
fi
assert_eq "CDT-166 multi-path content" "$(cat "$out")" "final"

# Equal-VER tie: prefer cold-dark-void over lexically later slug
echo "== CDT-166 equal-VER cold-dark-void prefer =="
rm_under_tmp "$TMP/home"
PROBE_EQ="skills/.pdh-eqver-probe"
mkdir -p "$CACHE_BASE/zzz-other/dev-team/1.2.3/skills"
mkdir -p "$CACHE_BASE/cold-dark-void/dev-team/1.2.3/skills"
printf 'zzz\n' > "$CACHE_BASE/zzz-other/dev-team/1.2.3/$PROBE_EQ"
printf 'cdv\n' > "$CACHE_BASE/cold-dark-void/dev-team/1.2.3/$PROBE_EQ"
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file "$PROBE_EQ"
)
rc=$?
assert_rc "CDT-166 equal-VER rc" "$rc" 0
assert_contains "CDT-166 equal-VER prefers cold-dark-void" "$out" "/cache/cold-dark-void/dev-team/1.2.3/"
assert_eq "CDT-166 equal-VER content" "$(cat "$out")" "cdv"

# CDT-232: equal-VER cold-dark-void preference, proven at STANZA level too.
: > "$CACHE_BASE/zzz-other/dev-team/1.2.3/skills/plugin-dir.sh"
: > "$CACHE_BASE/cold-dark-void/dev-team/1.2.3/skills/plugin-dir.sh"
pdh=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH" )
assert_eq "stanza equal-VER prefers cold-dark-void" "$pdh" "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/1.2.3"

# AC-6: stanza alone multi-slug → highest VER PDH
echo "== CDT-166 stanza multi-slug =="
rm_under_tmp "$TMP/home"
mkdir -p "$CACHE_BASE/zzz-wins-path/dev-team/0.50.0/skills"
mkdir -p "$CACHE_BASE/aaa-loses-path/dev-team/2.0.0/skills"
: > "$CACHE_BASE/zzz-wins-path/dev-team/0.50.0/skills/plugin-dir.sh"
: > "$CACHE_BASE/aaa-loses-path/dev-team/2.0.0/skills/plugin-dir.sh"
pdh=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH"
)
assert_contains "CDT-166 stanza multi-slug /2.0.0" "$pdh" "/2.0.0"
if printf '%s' "$pdh" | grep -qF '/0.50.0'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL CDT-166 stanza multi-slug must not pick lower VER: [$pdh]"
  _pdt_fail_label "CDT-166 stanza multi-slug must not pick lower VER"
else
  PASS=$((PASS + 1))
  echo "  ok  CDT-166 stanza multi-slug not lower VER"
fi

# --- CDT-232: empty-PDH fail-mode (SPEC-002:142 "no new failure path") ---
echo "== empty-PDH fail-mode (SPEC-002:142) =="
rm_under_tmp "$TMP/home"
mkdir -p "$TMP/home"
pdh=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH" )
assert_eq "empty-PDH stanza yields empty PDH" "$pdh" ""
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" \
  bash -c 'PDH=""; bash "$PDH/skills/plugin-dir.sh" file skills/anything' 2>/dev/null )
rc=$?
assert_eq "empty-PDH stdout empty" "$out" ""
if [ "$rc" -ne 0 ]; then
  PASS=$((PASS + 1)); echo "  ok  empty-PDH exits non-zero (rc=$rc)"
else
  FAIL=$((FAIL + 1)); echo "  FAIL empty-PDH must exit non-zero"; _pdt_fail_label "empty-PDH must exit non-zero"
fi

# --- WP 1-11 / CDT-265: cwd tiers accept only the dev-team plugin itself ----
# plugin-dir.sh tier 1 (show-toplevel) and tier 2 (git-common-dir, or the cwd
# outside git) used to accept any root that held <relpath>. A consumer repo
# that carries its own skills/worktree-lib.sh therefore got that file executed
# by /worktree, /status worktree and /setup. Tiers 1 and 2 now require the root
# to BE the dev-team plugin; otherwise resolution goes straight on to the
# force, marketplace, cache and find tiers. Tier 0 (operator force) is
# unchanged. Every git call below runs with a private HOME and no system
# config, so no user git config (signing, hooks) can leak in.
echo "== WP 1-11 plugin-dir.sh cwd tiers accept only the dev-team plugin (CDT-265) =="
WP11="$TMP/wp11"
rm_under_tmp "$WP11"
mkdir -p "$WP11"
WP11="$(cd "$WP11" && pwd -P)"
WP11_HOME="$WP11/home"
WP11_CACHE="$WP11_HOME/.claude/plugins/cache/cold-dark-void/dev-team/9.9.9"
mkdir -p "$WP11_CACHE/skills/handoff"
printf 'installed\n' > "$WP11_CACHE/skills/worktree-lib.sh"
: > "$WP11_CACHE/skills/plugin-dir.sh"
printf '# prepass.sh finalize --sections <dir>\n' > "$WP11_CACHE/skills/handoff/prepass.sh"

wp11_git() {
  env -i PATH="$PATH" HOME="$WP11_HOME" GIT_CONFIG_NOSYSTEM=1 \
    GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t \
    git "$@"
}
# wp11_repo <dir> — a fresh git repo with one commit that holds README.
wp11_repo() {
  mkdir -p "$1"
  wp11_git -C "$1" init -b master -q 2>/dev/null
  printf 'base\n' > "$1/README"
  wp11_git -C "$1" add -A 2>/dev/null
  wp11_git -C "$1" commit -q -m base 2>/dev/null
}
# wp11_file <cwd> <relpath> — resolve from <cwd>; stdout = path, $WP11_ERR = stderr.
WP11_ERR="$WP11/stderr"
wp11_file() {
  ( cd "$1" && env -u CLAUDE_PLUGIN_ROOT HOME="$WP11_HOME" PDH_TRACE=1 bash "$LIB" file "$2" 2>"$WP11_ERR" )
}

# (a) RED on the old code: a foreign repo with a decoy worktree-lib.sh must
# resolve to the installed copy, not to the decoy.
WP11_FR="$WP11/foreign-repo"
wp11_repo "$WP11_FR"
mkdir -p "$WP11_FR/skills"
printf 'decoy\n' > "$WP11_FR/skills/worktree-lib.sh"
: > "$WP11_FR/skills/plugin-dir.sh"
out=$(wp11_file "$WP11_FR" skills/worktree-lib.sh)
assert_eq "WP11 foreign repo + decoy worktree-lib.sh resolves to the installed copy" "$out" "$WP11_CACHE/skills/worktree-lib.sh"
assert_contains "WP11 foreign repo resolution is the cache tier" "$(cat "$WP11_ERR")" "tier=cache"
out=$( cd "$WP11_FR" && env -u CLAUDE_PLUGIN_ROOT HOME="$WP11_HOME" bash "$LIB" root 2>/dev/null )
assert_eq "WP11 foreign repo + decoy plugin-dir.sh: root is the installed root" "$out" "$WP11_CACHE"

# (b) Negative controls: each identity half is load-bearing on its own.
# plugin.json names another plugin, agents/pm.md present -> the name grep decides.
mk_plugin_identity "$WP11_FR" "other-plugin" 1
out=$(wp11_file "$WP11_FR" skills/worktree-lib.sh)
assert_eq "WP11 control: agents/pm.md + plugin.json named other-plugin is rejected" "$out" "$WP11_CACHE/skills/worktree-lib.sh"
# plugin.json names dev-team but agents/pm.md is missing -> the file test decides.
mk_plugin_identity "$WP11_FR" "dev-team" 0
rm -f "$WP11_FR/agents/pm.md"
out=$(wp11_file "$WP11_FR" skills/worktree-lib.sh)
assert_eq "WP11 control: plugin.json dev-team without agents/pm.md is rejected" "$out" "$WP11_CACHE/skills/worktree-lib.sh"
# Positive: both halves present -> the repo IS the plugin and tier 1 accepts it.
mk_plugin_identity "$WP11_FR" "dev-team" 1
out=$(wp11_file "$WP11_FR" skills/worktree-lib.sh)
assert_eq "WP11 positive: dev-team identity accepts the cwd repo copy (tier 1)" "$out" "$WP11_FR/skills/worktree-lib.sh"
assert_contains "WP11 positive resolution is the worktree tier" "$(cat "$WP11_ERR")" "tier=worktree"

# (c) Outside git, tier 2 falls back to the cwd. A decoy there must be skipped.
WP11_NG="$WP11/not-a-repo"
mkdir -p "$WP11_NG/skills"
printf 'decoy\n' > "$WP11_NG/skills/worktree-lib.sh"
out=$(wp11_file "$WP11_NG" skills/worktree-lib.sh)
assert_eq "WP11 non-git cwd + decoy resolves to the installed copy" "$out" "$WP11_CACHE/skills/worktree-lib.sh"

# (d) Tier 2 (git-common-dir). The linked worktree lacks the file; the main
# checkout holds it. Foreign main -> skipped; dev-team main -> accepted.
WP11_MF="$WP11/main-foreign"
wp11_repo "$WP11_MF"
mkdir -p "$WP11_MF/skills"
printf 'decoy\n' > "$WP11_MF/skills/worktree-lib.sh"
wp11_git -C "$WP11_MF" add -A 2>/dev/null
wp11_git -C "$WP11_MF" commit -q -m decoy 2>/dev/null
wp11_git -C "$WP11_MF" worktree add -q -b side "$WP11/wt-foreign" HEAD~1 2>/dev/null
out=$(wp11_file "$WP11/wt-foreign" skills/worktree-lib.sh)
assert_eq "WP11 tier 2: linked worktree of a foreign main skips the main decoy" "$out" "$WP11_CACHE/skills/worktree-lib.sh"

WP11_MD="$WP11/main-devteam"
wp11_repo "$WP11_MD"
mk_plugin_identity "$WP11_MD"
mkdir -p "$WP11_MD/skills"
printf 'main-copy\n' > "$WP11_MD/skills/worktree-lib.sh"
wp11_git -C "$WP11_MD" add -A 2>/dev/null
wp11_git -C "$WP11_MD" commit -q -m plugin 2>/dev/null
wp11_git -C "$WP11_MD" worktree add -q -b side "$WP11/wt-devteam" HEAD~1 2>/dev/null
out=$(wp11_file "$WP11/wt-devteam" skills/worktree-lib.sh)
assert_eq "WP11 tier 2: linked worktree of the dev-team main accepts the main copy" "$out" "$WP11_MD/skills/worktree-lib.sh"
assert_contains "WP11 tier 2 resolution is the dev-main tier" "$(cat "$WP11_ERR")" "tier=dev-main"

# (e) verify: a foreign repo must not pose as an STM peer. The installed copy
# is legacy (--sections); the foreign repo carries a prepass with --events.
# Old code read that as "legacy root shadowed by STM source" (rc 2).
WP11_VF="$WP11/verify-foreign"
wp11_repo "$WP11_VF"
mkdir -p "$WP11_VF/skills/handoff"
printf '# prepass.sh finalize --events <dir|file>\n' > "$WP11_VF/skills/handoff/prepass.sh"
( cd "$WP11_VF" && env -u CLAUDE_PLUGIN_ROOT HOME="$WP11_HOME" bash "$LIB" verify >/dev/null 2>&1 )
assert_rc "WP11 verify: a foreign repo with an --events prepass is not an STM peer (rc 0)" "$?" 0

# --- CDT-53-13: tree-wide bare sort -V tilde-map uniformity gate ---
# Product version-picks MUST use:
#   sed 's/-pre./~pre./' | sort -V | tail -1 | sed 's/~pre./-pre./'
# Bare sort-then-tail without the tilde map is forbidden (final 1.0.0 loses to
# retained 1.0.0-pre.N). Allowlist: this file's intentional hazard assertion.
echo "== tree bare sort -V uniformity =="
# bash 3.2 cannot parse a heredoc inside $( ) (AC5): the parser scans the
# substitution body for the matching ) and the python body derails it. Stage
# the gate script in $TMP (trap at top removes it) and feed it via stdin.
cat > "$TMP/bare-sort-gate.py" <<'PY'
import os, re, sys
root = sys.argv[1]
roots = [os.path.join(root, d) for d in ("commands", "skills", "agents")]
# Intentional: prove bare ranks wrong (this test file only).
allow_substr = (
    'bare=$(printf',
    'hazard: bare sort -V prefers pre',
)
pat = re.compile(r'sort\s+-V\s*\|\s*tail')
hits = []
self_name = "plugin-dir-test.sh"
for base in roots:
    for dp, dns, fns in os.walk(base):
        for fn in fns:
            if not (fn.endswith(".md") or fn.endswith(".sh")):
                continue
            # This file hosts the intentional bare hazard + the gate itself.
            if fn == self_name:
                continue
            path = os.path.join(dp, fn)
            try:
                lines = open(path, encoding="utf-8", errors="ignore").read().splitlines()
            except OSError:
                continue
            for i, line in enumerate(lines, 1):
                if not pat.search(line):
                    continue
                # Tilde-mapped pipeline on same line → OK
                if "s/-pre" in line and "~pre" in line:
                    continue
                # Comments / prose (not executable pipeline) → skip
                stripped = line.lstrip()
                if stripped.startswith("#") or stripped.startswith("<!--"):
                    continue
                # Markdown prose mentioning the pipeline without running it
                if line.strip().startswith("`") and "find " not in line and "$(" not in line:
                    continue
                # echo/printf diagnostic strings (not a version pick)
                if re.match(r'''^(echo|printf)\b''', stripped):
                    continue
                if any(a in line for a in allow_substr):
                    continue
                rel = os.path.relpath(path, root)
                hits.append(f"{rel}:{i}:{line.rstrip()}")
if hits:
    print("\n".join(hits))
PY
bare_hits=$(python3 - "$REPO_ROOT" <"$TMP/bare-sort-gate.py")
if [ -z "$bare_hits" ]; then
  PASS=$((PASS + 1))
  echo "  ok  no bare product sort -V | tail sites"
else
  FAIL=$((FAIL + 1))
  echo "  FAIL bare product sort -V | tail (need tilde map):"
  _pdt_fail_label "bare product sort -V | tail (need tilde map)"
  printf '%s\n' "$bare_hits" | sed 's/^/    /'
fi

# --- CDT-234: cache-resolver coverage gate (T5a discovery + extraction) ----
# SPEC-002 "Cache-resolver coverage gate" / "Resolver uniformity" (AC7). This
# is a COVERAGE gate, not a checklist of known sites: it enumerates every
# non-stanza cache resolver in the tree mechanically so a new (unported) site
# fails the gate instead of shipping silently defective. Bash+awk/sed only
# (R4 ruling) — the existing python3 tree-gate block above is untouched.
echo "== CDT-234 cache-resolver discovery (coverage gate) =="

# Recorded expected count (v1.27.5): 11 single-line embed-one.sh locators
# (7 behavioral agents + advisor + agent-memory/protocol.md +
# agent-memory/advisor-protocol.md + wrap-ticket) + 3 multiline hook-runtime
# bootstraps = 14. A mismatch in EITHER direction MUST
# fail loudly and print the discovered set — a 15th site is a gate failure
# until a human ports it or names it, not a silent pass.
EXPECTED_RESOLVER_COUNT=14

# Named exclusions — `path:line|rationale`. A site the predicate legitimately
# catches but which cannot be extracted and executed standalone. SPEC-002
# requires each one to be named WITH its rationale in the harness OUTPUT (not
# only in a comment): an exclusion a reader cannot see applied is not
# auditable, which is the same over-claim class as a predicate with a blind
# spot. A named exclusion that no longer matches the predicate is a stale
# exclusion (a hole) and MUST fail the gate.
NAMED_EXCLUSIONS=(
  "skills/plugin-dir.sh:358|canonical path_ver_pick ranker, not a copy of it: \$cache and \$rel are function-scope locals and path_ver_pick is a shell function at skills/plugin-dir.sh:64, so the line cannot be extracted and executed standalone; its behaviour is gated directly through the plugin-dir.sh CLI tier-4 fixtures above"
)

# Discovery: anchored on the SPEC-002 structural invariant — a slug-free
# `-path '*/dev-team/*'` (or double-quoted) glob — not on a `.claude/plugins/
# cache` literal spelling. CDT-232 proved the literal-path anchor vacuous: a
# variable-rooted `find "$cache" -path '*/dev-team/*/...'` never puts the
# literal cache path on the `find` line, so it was invisible to the old
# predicate while still being a live CDT-166-defective resolver shape (see
# skills/plugin-dir.sh:327 for the prevailing variable-rooted idiom in this
# tree). The glob may sit on the `find` line itself (single-line family, the
# plugin-dir.sh tier-4 idiom, and any other variable-rooted spelling) or on
# the very next physical line (the multiline hook-runtime family, whose
# `_pdh_hit=$(find ... \` wraps its arguments before `-path`); a site is
# resolved by walking one line back from the glob when the glob's own line
# has no `find`. The leading backslash on \-path keeps the pattern from
# being parsed as an option by grep implementations that reject a leading
# '-' in PATTERN (same rationale as derive_target below).
#
# Exclusions: canonical stanza emissions — the first-fence shape (`PDH=$( {`)
# and, since CDT-502-C5, the later-fence wrapper shape (`PDH="${PDH:-$(`:
# the managed partial skills/lib/pdh-later-fence.sh and every carrier line
# expanded from it) —, skill-lint fixtures (deliberately drifted copies), this
# harness's own file (hosts the CDT-53-13 hazard assertion plus this gate),
# comment/prose lines (a line merely describing the shape — e.g. plugin-dir.sh's
# own header comment, "Find fallback: find ... -path '*/dev-team/*/<relpath>'"
# — is not a resolver), and the NAMED_EXCLUSIONS declared above. specs/ is
# prose, out of scope. A broad pattern exclusion would risk hiding a future
# genuine blind spot; naming the one file+line that cannot be extracted does
# not.
#
# The stages below are kept SEPARATE (rather than collapsed into one grep
# pipeline) so the harness can print the full audit chain:
#   predicate matches - mechanical (shape) exclusions - named exclusions
#     = extracted and executed
predicate_matches=$(
  cd "$REPO_ROOT" &&
  grep -rn --include='*.md' --include='*.sh' -E "\-path[[:space:]]+[\"']\*/dev-team/\*" \
    agents skills commands docs 2>/dev/null
)
predicate_count=$(printf '%s\n' "$predicate_matches" | grep -c . || true)

# Mechanical (shape) exclusions, applied in a fixed order so every excluded
# line is counted exactly once, in its first matching category.
excl_fixtures=$(printf '%s\n' "$predicate_matches" | grep -c 'skill-lint/fixtures/' || true)
stage_a=$(printf '%s\n' "$predicate_matches" | grep -v 'skill-lint/fixtures/' || true)
excl_self=$(printf '%s\n' "$stage_a" | grep -c '^skills/plugin-dir-test\.sh:' || true)
stage_b=$(printf '%s\n' "$stage_a" | grep -v '^skills/plugin-dir-test\.sh:' || true)
excl_stanza=$(printf '%s\n' "$stage_b" | grep -cF 'PDH=$( {' || true)
glob_lines=$(printf '%s\n' "$stage_b" | grep -vF 'PDH=$( {' || true)

# Remaining shape exclusion: the later-fence wrapper (CDT-502-C5). The managed
# partial and every carrier line expanded from it hold the full cascade's
# -path globs inside `PDH="${PDH:-$( … )}"` — the second canonical text, not a
# standalone resolver. The shape is disjoint from `PDH=$( {`, so no line is
# counted twice.
excl_wrapper=$(printf '%s\n' "$glob_lines" | grep -cF 'PDH="${PDH:-$(' || true)
glob_lines=$(printf '%s\n' "$glob_lines" | grep -vF 'PDH="${PDH:-$(' || true)

# Remaining shape exclusion: comment/prose lines — a line that merely
# DESCRIBES the glob (plugin-dir.sh:34 documents the tier-4 fallback) and any
# glob line with no `find` on it or on the line immediately above it.
excl_prose=0
resolver_hits=""
if [ -n "$glob_lines" ]; then
  while IFS= read -r glob_line; do
    [ -n "$glob_line" ] || continue
    g_file=$(printf '%s' "$glob_line" | cut -d: -f1)
    g_line=$(printf '%s' "$glob_line" | cut -d: -f2)
    g_content=$(printf '%s' "$glob_line" | cut -d: -f3-)
    if printf '%s' "$g_content" | grep -q '\bfind\b'; then
      if printf '%s' "$g_content" | grep -qE '^[[:space:]]*(#|<!--)'; then
        excl_prose=$((excl_prose + 1))
      else
        resolver_hits="${resolver_hits:+$resolver_hits
}$glob_line"
      fi
      continue
    fi
    p_line=$((g_line - 1))
    p_content=$(sed -n "${p_line}p" "$REPO_ROOT/$g_file")
    if printf '%s' "$p_content" | grep -q '\bfind\b' \
       && ! printf '%s' "$p_content" | grep -qE '^[[:space:]]*(#|<!--)'; then
      resolver_hits="${resolver_hits:+$resolver_hits
}$g_file:$p_line:$p_content"
    else
      excl_prose=$((excl_prose + 1))
    fi
  done <<< "$glob_lines"
fi
excl_mechanical=$((excl_fixtures + excl_self + excl_stanza + excl_wrapper + excl_prose))

# Named exclusions — subtracted LAST, from the resolver set, and reported by
# path:line with the rationale. A named exclusion that no longer matches the
# predicate is stale (it may be hiding a real hole) and fails the gate.
excl_named=0
named_report=""
for _ne in "${NAMED_EXCLUSIONS[@]}"; do
  ne_site="${_ne%%|*}"
  ne_why="${_ne#*|}"
  if printf '%s\n' "$resolver_hits" | grep -q "^${ne_site}:"; then
    resolver_hits=$(printf '%s\n' "$resolver_hits" | grep -v "^${ne_site}:" || true)
    excl_named=$((excl_named + 1))
    named_report="${named_report:+$named_report
}      $ne_site — $ne_why"
  else
    FAIL=$((FAIL + 1))
    echo "  FAIL stale named exclusion: $ne_site no longer matches the discovery predicate"
    _pdt_fail_label "stale named exclusion: $ne_site"
    echo "       (a named exclusion that stops matching may be hiding a real hole — re-derive or remove it)"
  fi
done

if [ -z "$resolver_hits" ]; then
  resolver_count=0
else
  resolver_count=$(printf '%s\n' "$resolver_hits" | grep -c .)
fi
# bash 3.2: no mapfile (CDT-285) — split one path per line (herestring adds
# the trailing newline, exactly like the mapfile form).
resolver_lines=()
while IFS= read -r _resolver_line; do
  resolver_lines+=("$_resolver_line")
done <<< "$resolver_hits"

# Full audit chain on stdout: a reader of the output can see that a named
# exclusion was applied, and which one.
echo "  predicate matches (-path '*/dev-team/*' under agents skills commands docs): $predicate_count"
echo "  - mechanical (shape) exclusions: $excl_mechanical"
echo "      canonical stanza emissions (line contains 'PDH=\$( {'): $excl_stanza"
echo "      later-fence wrapper emissions (line contains 'PDH=\"\${PDH:-\$(' — the managed partial + its carriers): $excl_wrapper"
echo "      harness self (skills/plugin-dir-test.sh): $excl_self"
echo "      skill-lint fixtures (deliberately drifted copies): $excl_fixtures"
echo "      comment/prose lines (describe the glob, do not run it): $excl_prose"
echo "  - named exclusions: $excl_named"
if [ -n "$named_report" ]; then
  printf '%s\n' "$named_report"
fi
echo "  = discovered $resolver_count non-stanza cache-resolver site(s) extracted and executed"

if [ "$resolver_count" -eq 0 ]; then
  FAIL=$((FAIL + 1))
  echo "  FAIL coverage discovery found ZERO resolvers — discovery predicate rotted (vacuity guard)"
  _pdt_fail_label "coverage discovery found ZERO resolvers (vacuity guard)"
elif [ "$resolver_count" -ne "$EXPECTED_RESOLVER_COUNT" ]; then
  FAIL=$((FAIL + 1))
  echo "  FAIL coverage count mismatch: found=$resolver_count want=$EXPECTED_RESOLVER_COUNT"
  _pdt_fail_label "coverage count mismatch: found=$resolver_count want=$EXPECTED_RESOLVER_COUNT"
  echo "  discovered sites:"
  printf '%s\n' "$resolver_hits" | sed 's/^/    /'
else
  PASS=$((PASS + 1))
  echo "  ok  coverage count matches expected ($EXPECTED_RESOLVER_COUNT)"
fi

# Extraction — single-line family (embed-one.sh locators): the physical line
# carries the whole `find ... | cut -f3` pipeline. Extract from the first
# `find` token to end-of-line, stripping one optional trailing " )" (the
# enclosing command substitution's closer).
extract_single_line_resolver() {
  local file="$1" lineno="$2" out
  out=$(sed -n "${lineno}p" "$REPO_ROOT/$file" | grep -oE 'find .*') || out=""
  if [ -z "$out" ]; then
    echo "FATAL: extraction failed (no 'find' token) at $file:$lineno" >&2
    return 1
  fi
  out="${out%" )"}"
  printf '%s' "$out"
}

# Extraction — multiline family (hook-runtime `_pdh_hit=$(find ...)`
# bootstraps): start at the `_pdh_hit=$(find ` line, accumulate every
# following physical line, stop at (and include) the terminator line
# containing `) || _pdh_hit=""`. Deliberately NOT "chain only while the
# previous line ends in a backslash": skills/transcript-mirror/hook-shim.sh
# embeds a multi-line awk PROGRAM inside an unterminated single-quoted
# string, so intermediate lines carry no trailing backslash. Scanning to the
# terminator text is the only anchor correct for all three real sites. An
# unterminated block (no terminator found before EOF) is a loud failure,
# never a silent skip.
extract_multiline_resolver() {
  local file="$1" start="$2"
  local path="$REPO_ROOT/$file"
  local total end lineno line block=""
  total=$(wc -l < "$path")
  end=""
  lineno="$start"
  while [ "$lineno" -le "$total" ]; do
    line=$(sed -n "${lineno}p" "$path")
    if [ -z "$block" ]; then block="$line"; else block="$block
$line"; fi
    if printf '%s' "$line" | grep -qF ') || _pdh_hit=""'; then
      end="$lineno"
      break
    fi
    lineno=$((lineno + 1))
  done
  if [ -z "$end" ]; then
    echo "FATAL: unterminated multiline resolver block at $file:$start (no ') || _pdh_hit=\"\"' terminator found before EOF)" >&2
    return 1
  fi
  printf '%s' "$block"
}

# Derive <target> from the site's own `-path` glob (shape:
# '*/dev-team/*/<target>') rather than hard-coding it per site. The leading
# backslash on \-path keeps the pattern from being parsed as an option by
# grep implementations that reject a leading '-' in PATTERN.
derive_target() {
  local resolver_text="$1" glob target
  glob=$(printf '%s' "$resolver_text" | grep -oE "\-path '[^']*'" | head -1 | sed -E "s/^-path '//; s/'\$//")
  if [ -z "$glob" ]; then
    return 1
  fi
  target="${glob#\*/dev-team/\*/}"
  printf '%s' "$target"
}

# Execute an extracted resolver under a synthetic $HOME. Writes to a scratch
# file under $TMP and runs it with a fresh bash process (never `bash -c` on
# raw extracted text — the embedded single quotes / $'\t' ANSI-C quoting
# would need a second escaping pass to survive as one shell argument). Sets
# globals RESOLVE_OUT / RESOLVE_RC. Returns 1 with a loud FATAL (empty stdout,
# RESOLVE_RC=1) when a multiline terminator carries trailing text and the
# `|| _pdh_hit=""` fallback cannot be split — the caller's (d) assertions then
# fail with their own site labels. $FOREIGN (established above, for the
# branch-1-bypass proof) has neither skills/memory-store/embed-one.sh nor
# skills/plugin-dir.sh, so the dev-checkout fast path in the ORIGINAL site
# expression cannot short-circuit here — moot in practice since extraction
# already excludes that guard, kept as a belt-and-braces fixture property.
resolver_exec() {
  local family="$1" text="$2" home="$3" script stripped
  script="$TMP/cdt234-resolver-exec.sh"
  stripped=""
  if [ "$family" = "multiline" ]; then
    # CDT-236 G3: the block ends `… ) || _pdh_hit=""`, which flattens the
    # command-substitution status to 0, and a trailing `printf %s
    # "$_pdh_hit"` (the only way to read the value back) makes the script
    # status printf's. Split the terminator so the substitution status is
    # saved BEFORE the `||` fallback runs, keep the fallback's semantics,
    # and exit on that saved status. RESOLVE_RC is then the pipeline's own
    # status, so clause (d)'s exit half bites for this family too.
    #
    # CDT-236 TL round (strip fidelity): the split is an END-ANCHORED sed,
    # while the extraction anchor (:928) is a substring scan. A terminator
    # with trailing text (e.g. `… ) || _pdh_hit=""  ;;` in a case arm) is
    # therefore found by extraction and NOT stripped: the fallback would stay
    # inside the assignment, `$?` would read 0, and clause (d)'s exit half
    # would be silently vacuous again — the exact class this fix closes.
    # Verify the split applied; a site whose fallback cannot be split is a
    # loud failure, never an assertion of a status the harness cannot capture.
    stripped=$(printf '%s\n' "$text" | sed 's/) || _pdh_hit=""[[:space:]]*$/)/')
    if printf '%s\n' "$stripped" | grep -qF '|| _pdh_hit=""'; then
      echo "  FATAL: terminator ') || _pdh_hit=\"\"' is not the last text on its line — cannot split the fallback; clause (d) exit status would be vacuous" >&2
      RESOLVE_OUT=""
      RESOLVE_RC=1
      return 1
    fi
  fi
  {
    if [ "$family" = "multiline" ]; then
      printf '%s\n' "$stripped"
      printf '__pdh_rc=$?\n'
      printf '[ "$__pdh_rc" -ne 0 ] && _pdh_hit=""\n'
      printf 'printf %%s "$_pdh_hit"\n'
      printf 'exit "$__pdh_rc"\n'
    else
      printf '%s\n' "$text"
    fi
  } > "$script"
  RESOLVE_OUT=$(cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$home" bash "$script" 2>/dev/null)
  RESOLVE_RC=$?
  rm_under_tmp "$script"
}

# --- T5b: per-site behavioural fixtures (AC1 / AC1a / AC4 / AC8) -----------
echo "== CDT-234 per-site behavioural coverage =="
CACHE_BASE_234="$TMP/home/.claude/plugins/cache"
if [ "$resolver_count" -gt 0 ]; then
  for hit in "${resolver_lines[@]}"; do
    [ -n "$hit" ] || continue
    r_file=$(printf '%s' "$hit" | cut -d: -f1)
    r_line=$(printf '%s' "$hit" | cut -d: -f2)
    site_label="$r_file:$r_line"
    if printf '%s' "$hit" | grep -q '_pdh_hit=\$(find'; then
      family="multiline"
    else
      family="single"
    fi

    if [ "$family" = "single" ]; then
      resolver_text=$(extract_single_line_resolver "$r_file" "$r_line")
      ext_rc=$?
    else
      resolver_text=$(extract_multiline_resolver "$r_file" "$r_line")
      ext_rc=$?
    fi
    if [ "$ext_rc" -ne 0 ] || [ -z "$resolver_text" ]; then
      FAIL=$((FAIL + 1))
      echo "  FAIL extraction failed for $site_label ($family)"
      _pdt_fail_label "extraction failed for $site_label ($family)"
      continue
    fi
    PASS=$((PASS + 1))
    echo "  ok  extracted resolver at $site_label ($family)"

    target=$(derive_target "$resolver_text")
    if [ -z "$target" ]; then
      FAIL=$((FAIL + 1))
      echo "  FAIL could not derive <target> for $site_label"
      _pdt_fail_label "could not derive <target> for $site_label"
      continue
    fi
    target_dir=$(dirname "$target")

    # (a) numeric-not-lexical: cold-dark-void/10.0.0 must beat zzz-other/2.0.0
    rm_under_tmp "$TMP/home"
    mkdir -p "$CACHE_BASE_234/zzz-other/dev-team/2.0.0/$target_dir"
    mkdir -p "$CACHE_BASE_234/cold-dark-void/dev-team/10.0.0/$target_dir"
    printf 'zzz-2\n' > "$CACHE_BASE_234/zzz-other/dev-team/2.0.0/$target"
    printf 'cdv-10\n' > "$CACHE_BASE_234/cold-dark-void/dev-team/10.0.0/$target"
    resolver_exec "$family" "$resolver_text" "$TMP/home"
    assert_rc "$site_label (a) numeric-not-lexical rc" "$RESOLVE_RC" 0
    # CDT-236 G1: SPEC-002 (a) claims the resolved path, so assert EQUALITY with
    # the fixture path — containment in /10.0.0/ passes a resolver that returns
    # a truncated, prefixed, or wrong-directory path.
    assert_eq "$site_label (a) resolves the cold-dark-void/10.0.0 fixture path exactly" "$RESOLVE_OUT" "$CACHE_BASE_234/cold-dark-void/dev-team/10.0.0/$target"

    # (b) 1.0.0 beats 1.0.0-pre.4 (tilde map still load-bearing)
    rm_under_tmp "$TMP/home"
    mkdir -p "$CACHE_BASE_234/zzz-other/dev-team/1.0.0/$target_dir"
    mkdir -p "$CACHE_BASE_234/zzz-other/dev-team/1.0.0-pre.4/$target_dir"
    printf 'final\n' > "$CACHE_BASE_234/zzz-other/dev-team/1.0.0/$target"
    printf 'pre\n' > "$CACHE_BASE_234/zzz-other/dev-team/1.0.0-pre.4/$target"
    resolver_exec "$family" "$resolver_text" "$TMP/home"
    assert_rc "$site_label (b) final-over-pre rc" "$RESOLVE_RC" 0
    if printf '%s' "$RESOLVE_OUT" | grep -qF '/1.0.0/' && ! printf '%s' "$RESOLVE_OUT" | grep -qF '1.0.0-pre'; then
      PASS=$((PASS + 1)); echo "  ok  $site_label (b) final outranks pre"
    else
      FAIL=$((FAIL + 1)); echo "  FAIL $site_label (b) final must outrank pre: [$RESOLVE_OUT]"; _pdt_fail_label "$site_label (b) final must outrank pre"
    fi

    # (c) equal <VER> across slugs prefers cold-dark-void (AC1a)
    rm_under_tmp "$TMP/home"
    mkdir -p "$CACHE_BASE_234/zzz-other/dev-team/1.2.3/$target_dir"
    mkdir -p "$CACHE_BASE_234/cold-dark-void/dev-team/1.2.3/$target_dir"
    printf 'zzz\n' > "$CACHE_BASE_234/zzz-other/dev-team/1.2.3/$target"
    printf 'cdv\n' > "$CACHE_BASE_234/cold-dark-void/dev-team/1.2.3/$target"
    resolver_exec "$family" "$resolver_text" "$TMP/home"
    assert_rc "$site_label (c) equal-VER rc" "$RESOLVE_RC" 0
    # CDT-236 G1: same tightening as (a) — equality with the cold-dark-void
    # fixture path, not containment in the slug/VER substring.
    assert_eq "$site_label (c) equal-VER resolves the cold-dark-void fixture path exactly" "$RESOLVE_OUT" "$CACHE_BASE_234/cold-dark-void/dev-team/1.2.3/$target"

    # (d) empty cache -> empty stdout, not a bare '/', not a non-zero exit (AC8)
    rm_under_tmp "$TMP/home"
    mkdir -p "$CACHE_BASE_234"
    resolver_exec "$family" "$resolver_text" "$TMP/home"
    assert_rc "$site_label (d) empty-cache rc" "$RESOLVE_RC" 0
    assert_eq "$site_label (d) empty-cache stdout empty" "$RESOLVE_OUT" ""
  done
else
  FAIL=$((FAIL + 1))
  echo "  FAIL per-site behavioural gate skipped — coverage discovery found 0 sites"
  _pdt_fail_label "per-site behavioural gate skipped (coverage discovery found 0 sites)"
fi

# --- T5c: permanent negative proof (AC3) ------------------------------------
# The tilde-mapped FULL-PATH sort -V arm (the CDT-166 defect) MUST still lose
# to fixture (a): this proves the hazard is real AND that the tilde map alone
# is not the fix. A bare (non-tilde-mapped) sort -V would only re-exercise
# the pre-existing CDT-53-13 hazard and does NOT satisfy this proof.
echo "== CDT-234 permanent negative proof (AC3) =="
rm_under_tmp "$TMP/home"
mkdir -p "$CACHE_BASE_234/zzz-other/dev-team/2.0.0/skills"
mkdir -p "$CACHE_BASE_234/cold-dark-void/dev-team/10.0.0/skills"
: > "$CACHE_BASE_234/zzz-other/dev-team/2.0.0/skills/plugin-dir.sh"
: > "$CACHE_BASE_234/cold-dark-void/dev-team/10.0.0/skills/plugin-dir.sh"
naive=$(
  find "$CACHE_BASE_234" -path '*/dev-team/*/skills/plugin-dir.sh' 2>/dev/null \
    | sed 's/-pre\./~pre./' | sort -V | tail -1 | sed 's/~pre\./-pre./'
)
assert_contains "CDT-234 negative proof: tilde-mapped full-path sort -V still picks /2.0.0/" "$naive" "/2.0.0/"
if printf '%s' "$naive" | grep -qF '/10.0.0/'; then
  FAIL=$((FAIL + 1))
  echo "  FAIL negative proof is vacuous — tilde map alone must NOT fix full-path ranking: [$naive]"
  _pdt_fail_label "negative proof is vacuous (tilde map alone does not fix full-path ranking)"
else
  PASS=$((PASS + 1))
  echo "  ok  negative proof not vacuous (tilde map alone does not fix full-path ranking)"
fi

# --- T5c: resolver uniformity (AC7) -----------------------------------------
# The 11 single-line embed-one.sh sites MUST be identical to the canonical
# home (skills/agent-memory/protocol.md) after stripping LEADING WHITESPACE
# only — strict byte-identity is explicitly NOT required and MUST NOT be
# gated (indentation legitimately differs by host document). The canonical
# home itself is SKIPPED in the loop below: a site compared with itself is a
# tautology (CDT-236 G2). 10 single-line copies are checked (11 single-line
# sites minus the canonical home); the floor 8 tolerates the loss of 2 copies
# and fails loudly at 7. The 3 multiline sites are exempt from uniformity
# (differing host indentation/control flow); they are covered by the
# behavioural gate above only.
echo "== CDT-234 resolver uniformity (AC7) =="
CANON_FILE="skills/agent-memory/protocol.md"
canon_line=""
for hit in "${resolver_lines[@]}"; do
  [ -n "$hit" ] || continue
  r_file=$(printf '%s' "$hit" | cut -d: -f1)
  if [ "$r_file" = "$CANON_FILE" ]; then
    canon_line=$(printf '%s' "$hit" | cut -d: -f2)
    break
  fi
done
if [ -z "$canon_line" ]; then
  FAIL=$((FAIL + 1))
  echo "  FAIL uniformity canonical home not found in discovered set: $CANON_FILE"
  _pdt_fail_label "uniformity canonical home not found in discovered set: $CANON_FILE"
else
  canon_text=$(sed -n "${canon_line}p" "$REPO_ROOT/$CANON_FILE" | sed -E 's/^[[:space:]]*//')
  PASS=$((PASS + 1))
  echo "  ok  uniformity canonical text loaded from $CANON_FILE:$canon_line"
  uniform_checked=0
  for hit in "${resolver_lines[@]}"; do
    [ -n "$hit" ] || continue
    if printf '%s' "$hit" | grep -q '_pdh_hit=\$(find'; then
      continue  # multiline sites are exempt from uniformity
    fi
    r_file=$(printf '%s' "$hit" | cut -d: -f1)
    r_line=$(printf '%s' "$hit" | cut -d: -f2)
    # CDT-236 G2: the canonical home compared against itself is a tautology —
    # it can never fail, so it asserts nothing and inflates the PASS count.
    # Only the copies prove the rule.
    [ "$r_file" = "$CANON_FILE" ] && continue
    site_line=$(sed -n "${r_line}p" "$REPO_ROOT/$r_file" | sed -E 's/^[[:space:]]*//')
    uniform_checked=$((uniform_checked + 1))
    assert_eq "uniformity $r_file:$r_line matches canonical (leading-ws-insensitive)" "$site_line" "$canon_text"
  done
  # Vacuity floor (CDT-236 G2): 10 single-line copies are checked (11
  # single-line sites minus the canonical home); the floor 8 tolerates the loss
  # of 2 copies and fails loudly at 7.
  if [ "$uniform_checked" -lt 8 ]; then
    FAIL=$((FAIL + 1))
    echo "  FAIL uniformity gate checked only $uniform_checked single-line sites (floor 8)"
    _pdt_fail_label "uniformity gate checked only $uniform_checked single-line sites (floor 8)"
  fi
fi

# --- CDT-237: PDH stanza branch-0 / branch-1 coverage ----------------------
# Every call site in this file runs the stanza via
# `env -u CLAUDE_PLUGIN_ROOT ... bash "$STANZA_SH"` (branch 0 unconditionally
# deleted) with cwd inside $FOREIGN, a synthetic dir with no
# skills/plugin-dir.sh (branch 1 unconditionally defeated). Neither branch
# had a single assertion on the RESOLVED PATH before this section — branch 0
# had zero coverage and branch 1's cwd resolution was never checked. These
# cases run the same extracted $STANZA_SH with fixtures aimed at each branch.
echo "== CDT-237 stanza branch-0 (CLAUDE_PLUGIN_ROOT, guarded) =="

# Branch-0 positive: CLAUDE_PLUGIN_ROOT set to a real directory containing
# skills/plugin-dir.sh (the guard) resolves to that exact root.
PLANTED_ROOT="$TMP/c237-branch0-planted"
mkdir -p "$PLANTED_ROOT/skills"
: > "$PLANTED_ROOT/skills/plugin-dir.sh"
pdh=$(
  cd "$FOREIGN" &&
  env CLAUDE_PLUGIN_ROOT="$PLANTED_ROOT" HOME="$TMP/c237-home-unused1" bash "$STANZA_SH"
)
assert_eq "CDT-237 branch-0 positive resolves planted CLAUDE_PLUGIN_ROOT" "$pdh" "$PLANTED_ROOT"

# Branch-0 guard-negative: CLAUDE_PLUGIN_ROOT set to a directory that does
# NOT contain skills/plugin-dir.sh must not resolve to that bogus root — the
# guard must fail closed and fall through. A populated cache (branch 3)
# below proves genuine fallthrough, not a lucky empty-PDH coincidence.
BOGUS_ROOT="$TMP/c237-branch0-bogus"
mkdir -p "$BOGUS_ROOT"
FALLTHROUGH_HOME="$TMP/c237-home-fallthrough"
FALLTHROUGH_ROOT="$FALLTHROUGH_HOME/.claude/plugins/cache/cold-dark-void/dev-team/3.0.0"
mkdir -p "$FALLTHROUGH_ROOT/skills"
: > "$FALLTHROUGH_ROOT/skills/plugin-dir.sh"
pdh=$(
  cd "$FOREIGN" &&
  env CLAUDE_PLUGIN_ROOT="$BOGUS_ROOT" HOME="$FALLTHROUGH_HOME" bash "$STANZA_SH"
)
assert_eq "CDT-237 branch-0 guard-negative falls through to cache, not bogus root" "$pdh" "$FALLTHROUGH_ROOT"

echo "== CDT-237 stanza branch-1 (cwd dev checkout) =="

# Branch-1 positive: cwd inside a synthetic checkout containing
# skills/plugin-dir.sh, CLAUDE_PLUGIN_ROOT unset, resolves to that cwd.
# WP 1-11: a cwd fixture that stands in for a dev checkout also needs the
# dev-team identity (mk_plugin_identity); the decoy-cwd cases are in the
# "WP 1-11 stanza" section below.
BRANCH1_CHECKOUT="$TMP/c237-branch1-checkout"
mkdir -p "$BRANCH1_CHECKOUT/skills"
: > "$BRANCH1_CHECKOUT/skills/plugin-dir.sh"
mk_plugin_identity "$BRANCH1_CHECKOUT"
pdh=$(
  cd "$BRANCH1_CHECKOUT" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/c237-home-unused2" bash "$STANZA_SH"
)
assert_eq "CDT-237 branch-1 positive resolves cwd" "$pdh" "$BRANCH1_CHECKOUT"

echo "== CDT-237 stanza precedence =="

# Branch 0 beats branch 1 when both are simultaneously satisfiable.
PREC_CWD1="$TMP/c237-prec-cwd1"
mkdir -p "$PREC_CWD1/skills"
: > "$PREC_CWD1/skills/plugin-dir.sh"
mk_plugin_identity "$PREC_CWD1"
PREC_ROOT0="$TMP/c237-prec-root0"
mkdir -p "$PREC_ROOT0/skills"
: > "$PREC_ROOT0/skills/plugin-dir.sh"
pdh=$(
  cd "$PREC_CWD1" &&
  env CLAUDE_PLUGIN_ROOT="$PREC_ROOT0" HOME="$TMP/c237-home-unused3" bash "$STANZA_SH"
)
assert_eq "CDT-237 precedence: branch 0 wins over satisfiable branch 1" "$pdh" "$PREC_ROOT0"

# Branch 1 beats branch 3 (cache) when both are simultaneously satisfiable
# (CLAUDE_PLUGIN_ROOT unset so branch 0 cannot compete).
PREC_CWD2="$TMP/c237-prec-cwd2"
mkdir -p "$PREC_CWD2/skills"
: > "$PREC_CWD2/skills/plugin-dir.sh"
mk_plugin_identity "$PREC_CWD2"
PREC_HOME="$TMP/c237-prec-home"
PREC_CACHE_ROOT="$PREC_HOME/.claude/plugins/cache/cold-dark-void/dev-team/5.0.0"
mkdir -p "$PREC_CACHE_ROOT/skills"
: > "$PREC_CACHE_ROOT/skills/plugin-dir.sh"
pdh=$(
  cd "$PREC_CWD2" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$PREC_HOME" bash "$STANZA_SH"
)
assert_eq "CDT-237 precedence: branch 1 (cwd) wins over populated cache (branch 3)" "$pdh" "$PREC_CWD2"

# Branch 1 beats branch 2 (marketplace) when both are simultaneously
# satisfiable (CLAUDE_PLUGIN_ROOT unset). Completes AC5 ("branch 1 wins
# over branches 2/3, each asserted"): every OTHER call site in this file
# runs inside $FOREIGN (no skills/plugin-dir.sh, branch 1 unsatisfiable),
# so without this case a stanza that silently swaps branch 1 and branch 2
# order stays green — a feat/* worktree with a marketplace clone in $HOME
# would then silently resolve to the clone instead of the checkout (the
# CDT-82 shadow class).
PREC_CWD3="$TMP/c237-prec-cwd3"
mkdir -p "$PREC_CWD3/skills"
: > "$PREC_CWD3/skills/plugin-dir.sh"
mk_plugin_identity "$PREC_CWD3"
PREC_HOME3="$TMP/c237-prec-home3"
PREC_MP_ROOT="$PREC_HOME3/.claude/plugins/marketplaces/prec-mp-slug"
mkdir -p "$PREC_MP_ROOT/skills" "$PREC_MP_ROOT/agents"
: > "$PREC_MP_ROOT/skills/plugin-dir.sh"
mk_plugin_identity "$PREC_MP_ROOT"
pdh=$(
  cd "$PREC_CWD3" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$PREC_HOME3" bash "$STANZA_SH"
)
assert_eq "CDT-237 precedence: branch 1 (cwd) wins over populated marketplace (branch 2)" "$pdh" "$PREC_CWD3"

echo "== CDT-237 stanza branch-0 quoting =="

# Branch-0's entire job is consuming a user-supplied env path (FR #48230),
# so quoting is its highest-value property. CLAUDE_PLUGIN_ROOT containing a
# space must resolve exactly — an unquoted `[ -f $CLAUDE_PLUGIN_ROOT/... ]`
# throws "binary operator expected" and silently falls through instead.
PLANTED_ROOT_SPACE="$TMP/c237-branch0-with space-root"
mkdir -p "$PLANTED_ROOT_SPACE/skills"
: > "$PLANTED_ROOT_SPACE/skills/plugin-dir.sh"
pdh=$(
  cd "$FOREIGN" &&
  env CLAUDE_PLUGIN_ROOT="$PLANTED_ROOT_SPACE" HOME="$TMP/c237-home-unused4" bash "$STANZA_SH"
)
assert_eq "CDT-237 branch-0 quoting: CLAUDE_PLUGIN_ROOT with a space resolves exactly" "$pdh" "$PLANTED_ROOT_SPACE"

echo "== CDT-237 stanza branch-1 pwd vs pwd -P (symlink) =="

# Bare `pwd` (logical, unresolved) is load-bearing for branch 1, not
# `pwd -P` (physical). A checkout reached through a symlink must resolve
# to the symlink path used to cd there, not the realpath — otherwise a
# compare against the SAME logical path the subshell cd'd to could never
# distinguish the two, which is exactly why this needs its own fixture
# rather than reusing the branch-1-positive case above.
BRANCH1_ACTUAL="$TMP/c237-branch1-actual"
mkdir -p "$BRANCH1_ACTUAL/skills"
: > "$BRANCH1_ACTUAL/skills/plugin-dir.sh"
mk_plugin_identity "$BRANCH1_ACTUAL"
BRANCH1_SYMLINK="$TMP/c237-branch1-symlink"
ln -s "$BRANCH1_ACTUAL" "$BRANCH1_SYMLINK"
pdh=$(
  cd "$BRANCH1_SYMLINK" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/c237-home-unused5" bash "$STANZA_SH"
)
assert_eq "CDT-237 branch-1 resolves logical cwd (pwd, not pwd -P) through a symlink" "$pdh" "$BRANCH1_SYMLINK"

# --- WP 1-11 / CDT-265 + CDT-348: stanza cwd identity and the _pr= branch ----
# The canonical stanza's cwd branch (branch 1) used to accept any cwd that held
# skills/plugin-dir.sh, so a consumer repo could supply the PDH. It now needs the
# dev-team identity (plugin.json naming dev-team + agents/pm.md), the same test
# as plugin-dir.sh tiers 1 and 2. The third branch, `_pr='${CLAUDE_PLUGIN_ROOT}'`,
# only fires when Claude Code has substituted the literal token with a real
# path (v1.18.14); left unsubstituted it is a relative path that must not match.
# The token is substituted here with awk (fixed string, values via ENVIRON) so
# only the bare `${CLAUDE_PLUGIN_ROOT}` spelling changes, as in Claude Code
# (the `${CLAUDE_PLUGIN_ROOT:-}` spelling in branch 0 must stay untouched).
echo "== WP 1-11 stanza: cwd identity + literal-token branch (CDT-265, CDT-348) =="
S11="$TMP/wp11-stanza"
rm_under_tmp "$S11"
mkdir -p "$S11"

# stanza_subst <out> <old> <new> [in] — copy [in] (default $STANZA_SH) to <out> with every fixed-string
# <old> replaced by <new>. Returns 3 when <old> never occurs (the edit did not
# land), so a mutation or substitution can never be silently vacuous.
stanza_subst() {
  local out="$1"
  OLD="$2" NEW="$3" awk '
    BEGIN { o = ENVIRON["OLD"]; n = ENVIRON["NEW"]; cnt = 0 }
    {
      s = $0; res = ""
      while ((i = index(s, o)) > 0) { res = res substr(s, 1, i - 1) n; s = substr(s, i + length(o)); cnt++ }
      print res s
    }
    END { if (cnt == 0) exit 3 }
  ' "${4:-$STANZA_SH}" > "$out"
}

# Planted-text control: the canonical holds the literal-token branch exactly once.
tok_n=$(grep -cF "_pr='\${CLAUDE_PLUGIN_ROOT}'" "$STANZA_SH" || true)
assert_eq "WP11 stanza holds the _pr='\${CLAUDE_PLUGIN_ROOT}' branch exactly once" "$tok_n" "1"

# Fixtures. Cache-only HOME, and a HOME with marketplace + cache both present.
S11_HOME_CACHE="$S11/home-cache"
S11_CACHE="$S11_HOME_CACHE/.claude/plugins/cache/cold-dark-void/dev-team/7.7.7"
mkdir -p "$S11_CACHE/skills"
: > "$S11_CACHE/skills/plugin-dir.sh"
S11_HOME_MP="$S11/home-mp"
S11_MP="$S11_HOME_MP/.claude/plugins/marketplaces/some-slug"
S11_MP_CACHE="$S11_HOME_MP/.claude/plugins/cache/cold-dark-void/dev-team/7.7.7"
mkdir -p "$S11_MP/skills" "$S11_MP/agents" "$S11_MP_CACHE/skills"
: > "$S11_MP/skills/plugin-dir.sh"
mk_plugin_identity "$S11_MP"
: > "$S11_MP_CACHE/skills/plugin-dir.sh"
# The root Claude Code would substitute for the token (not a cwd, not a dev checkout).
S11_ROOT="$S11/loaded-plugin"
mkdir -p "$S11_ROOT/skills"
: > "$S11_ROOT/skills/plugin-dir.sh"
# A consumer repo that carries a decoy plugin-dir.sh and a decoy worktree-lib.sh.
S11_DECOY="$S11/consumer-repo"
mkdir -p "$S11_DECOY/skills"
: > "$S11_DECOY/skills/plugin-dir.sh"
printf 'decoy\n' > "$S11_DECOY/skills/worktree-lib.sh"
# A dev checkout: the dev-team identity present.
S11_DEV="$S11/dev-checkout"
mkdir -p "$S11_DEV/skills"
: > "$S11_DEV/skills/plugin-dir.sh"
mk_plugin_identity "$S11_DEV"
# A cwd that holds nothing.
S11_EMPTY="$S11/empty-cwd"
mkdir -p "$S11_EMPTY"

# Substituted stanzas (what Claude Code feeds the shell).
S11_SUB="$S11/stanza-sub.sh"
stanza_subst "$S11_SUB" '${CLAUDE_PLUGIN_ROOT}' "$S11_ROOT"
assert_rc "WP11 token substitution landed" "$?" 0
assert_eq "WP11 substituted stanza has no bare token left" "$(grep -cF '${CLAUDE_PLUGIN_ROOT}' "$S11_SUB" || true)" "0"
assert_eq "WP11 substituted stanza keeps branch 0 (:-) spelling" "$(grep -cF '${CLAUDE_PLUGIN_ROOT:-}' "$S11_SUB" || true)" "1"
S11_BOGUS="$S11/no-plugin-here"
mkdir -p "$S11_BOGUS"
S11_SUB_BOGUS="$S11/stanza-sub-bogus.sh"
stanza_subst "$S11_SUB_BOGUS" '${CLAUDE_PLUGIN_ROOT}' "$S11_BOGUS"

# CDT-265: decoy cwd resolves to the installed copy, not the decoy (RED on old).
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$STANZA_SH" )
assert_eq "WP11 stanza: decoy cwd (plugin-dir.sh only) resolves to the installed copy" "$pdh" "$S11_CACHE"
# Controls: each identity half is load-bearing on its own.
mk_plugin_identity "$S11_DECOY" "other-plugin" 1
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$STANZA_SH" )
assert_eq "WP11 stanza control: agents/pm.md + plugin.json named other-plugin is rejected" "$pdh" "$S11_CACHE"
mk_plugin_identity "$S11_DECOY" "dev-team" 0
rm -f "$S11_DECOY/agents/pm.md"
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$STANZA_SH" )
assert_eq "WP11 stanza control: plugin.json dev-team without agents/pm.md is rejected" "$pdh" "$S11_CACHE"
rm -f "$S11_DECOY/.claude-plugin/plugin.json"
: > "$S11_DECOY/agents/pm.md"
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$STANZA_SH" 2>"$S11/err-nojson" )
assert_eq "WP11 stanza control: agents/pm.md without plugin.json is rejected" "$pdh" "$S11_CACHE"
assert_eq "WP11 stanza control: the missing plugin.json adds no stderr noise" "$(cat "$S11/err-nojson")" ""
# Positive: the dev checkout (identity present) is accepted as before.
pdh=$( cd "$S11_DEV" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$STANZA_SH" )
assert_eq "WP11 stanza positive: dev-team identity accepts the cwd" "$pdh" "$S11_DEV"

# CDT-348: literal-token branch. Positive: a substituted real root wins over
# the marketplace and cache tiers from a cwd that holds nothing.
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_SUB" )
assert_eq "WP11 _pr positive: a substituted root wins over marketplace and cache" "$pdh" "$S11_ROOT"
# Negative: substituted with a path that has no skills/plugin-dir.sh -> falls through.
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_SUB_BOGUS" )
assert_eq "WP11 _pr negative: a substituted path without plugin-dir.sh falls through to the marketplace" "$pdh" "$S11_MP"
# Negative: the token left unsubstituted (real stanza text) does not fire and
# never leaks into PDH.
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$STANZA_SH" )
assert_eq "WP11 _pr negative: the unsubstituted token falls through to the marketplace" "$pdh" "$S11_MP"
assert_eq "WP11 _pr negative: the unsubstituted token never leaks into PDH" "$(printf '%s' "$pdh" | grep -cF 'CLAUDE_PLUGIN_ROOT' || true)" "0"
# Hijack through the literal token: unsubstituted, `$_pr` is the relative path
# `${CLAUDE_PLUGIN_ROOT}/skills/plugin-dir.sh`. A consumer repo that holds a
# directory with that literal name would be accepted, PDH would be the literal
# text, and `bash "$PDH/skills/plugin-dir.sh"` would run the repo's copy (the
# CDT-265 shadow, through the third branch). RED before the `$_pr` guard.
S11_LIT="$S11/literal-dir-repo"
mkdir -p "$S11_LIT"/'${CLAUDE_PLUGIN_ROOT}'/skills
: > "$S11_LIT"/'${CLAUDE_PLUGIN_ROOT}'/skills/plugin-dir.sh
pdh=$( cd "$S11_LIT" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$STANZA_SH" )
assert_eq "WP11 _pr negative: a repo dir literally named \${CLAUDE_PLUGIN_ROOT} is not accepted" "$pdh" "$S11_MP"
pdh=$( cd "$S11_LIT" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_SUB" )
assert_eq "WP11 _pr positive: the guard does not reject a substituted absolute root" "$pdh" "$S11_ROOT"
pdh=$( cd "$S11_LIT" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash -u "$STANZA_SH" 2>&1 )
assert_eq "WP11 set -u: a literal-named repo dir is not accepted" "$pdh" "$S11_MP"

# Precedence: a shadowing consumer repo in cwd must not beat the substituted
# root (RED on old: the decoy cwd branch won).
mk_plugin_identity "$S11_DECOY" "other-plugin" 1
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_SUB" )
assert_eq "WP11 _pr precedence: a substituted root beats a shadowing consumer repo" "$pdh" "$S11_ROOT"
# Pin (v1.18.14 ordering intent): the branch sits AFTER the cwd check, so an
# active dev checkout is not shadowed by the substituted root.
pdh=$( cd "$S11_DEV" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_SUB" )
assert_eq "WP11 _pr precedence: a dev checkout cwd beats the substituted root" "$pdh" "$S11_DEV"
# Branch 0 still beats the substituted root.
pdh=$( cd "$S11_EMPTY" && env CLAUDE_PLUGIN_ROOT="$S11_BOGUS" HOME="$S11_HOME_MP" bash "$S11_SUB" )
assert_eq "WP11 _pr precedence: a CLAUDE_PLUGIN_ROOT without plugin-dir.sh falls through to the substituted root" "$pdh" "$S11_ROOT"

# CDT-238: the stanza must run under set -u (CLAUDE_PLUGIN_ROOT unset, no
# unguarded expansion). Branches: cwd identity, decoy -> cache, _pr, none.
#
# Scope decision (AC3): set -u coverage is THIS block's five branch executions,
# not all caller sites in the tree (measured 2026-11-17, CDT-646: 92 caller
# files, 106 first-fence emissions). The five runs collectively exercise
# every stanza branch (0, the `_pr` branch substituted and unsubstituted, cwd
# identity, fall-through) once under -u, so they are the union of what any other
# call site could prove about the shell option. (A sixth `-u` run of the
# canonical text — the CDT-265 literal-dir negative above — re-bites branch 1
# under -u; it is extra coverage, not part of the five-branch set.) The
# remaining bare-`bash` runs
# assert branch *semantics*; re-running each of them under -u would duplicate
# the shell-option property without adding bite.
pdh=$( cd "$S11_DEV" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash -u "$STANZA_SH" 2>&1 )
assert_eq "WP11 set -u: cwd identity branch" "$pdh" "$S11_DEV"
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash -u "$STANZA_SH" 2>"$S11/err-m5-green" )
assert_eq "WP11 set -u: decoy cwd falls through to the cache" "$pdh" "$S11_CACHE"
# GREEN control for mutant M5 (mutants block below): this same scenario on the
# unmutated text resolves the cache tier and stays quiet on stderr.
assert_eq "WP11 set -u: the unmutated branch-0 run adds no stderr" "$(cat "$S11/err-m5-green")" ""
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash -u "$S11_SUB" 2>&1 )
assert_eq "WP11 set -u: substituted _pr branch" "$pdh" "$S11_ROOT"
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash -u "$STANZA_SH" 2>&1 )
assert_eq "WP11 set -u: unsubstituted _pr falls through to the marketplace" "$pdh" "$S11_MP"
pdh=$( cd "$S11_EMPTY" && env CLAUDE_PLUGIN_ROOT="$S11_ROOT" HOME="$S11_HOME_MP" bash -u "$STANZA_SH" 2>&1 )
assert_eq "WP11 set -u: branch 0 (CLAUDE_PLUGIN_ROOT set)" "$pdh" "$S11_ROOT"

# CDT-238 AC4 — set -e is pinned, pipefail is declined with the evidence.
# set -e green pin: SPEC-002 § "Locating `plugin-dir.sh` itself" (the "no new
# failure path" claim) says the no-plugin-anywhere path must yield an empty PDH,
# not a new failure. A `set -e` host takes the
# assignment's exit status, so an empty PDH that exits non-zero would abort an
# embed script. This pins the empty-PDH path against future stanza edits.
S11_HOME_NONE="$S11/home-none"
mkdir -p "$S11_HOME_NONE"
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_NONE" bash -e "$STANZA_SH" 2>"$S11/err-sete" )
rc_sete=$?
assert_eq "WP11 set -e: empty-PDH scenario yields empty PDH" "$pdh" ""
assert_eq "WP11 set -e: empty-PDH scenario exits 0 (no-new-failure-path)" "$rc_sete" "0"
assert_eq "WP11 set -e: empty-PDH scenario adds no stderr" "$(cat "$S11/err-sete")" ""
# pipefail: DECLINED, not asserted. No stanza-carrying site runs the stanza
# under `set -o pipefail` today — the transcript-mirror embeds (compact-,
# summarize-, transcript-*.sh, hook-shim.sh) are plain `set -u`
# (`skills/transcript-mirror/transcript-mirror.sh` itself is `set -uo pipefail`
# but carries no stanza), and the `set -uo pipefail` fence in
# skills/init-orchestration/SKILL.md:773 is a different fence from the one that
# carries the stanza (:124 carries neither -e nor pipefail). The probe: under
# pipefail, the final `find … | awk | sort | tail | cut | xargs | xargs`
# pipeline exits 1 when the cache tier matches nothing (`find` exits 1 on a
# nonexistent path even with 2>/dev/null); without pipefail the trailing
# `xargs -r` masks it with 0 — which is why the `set -e`-only pin is green. So
# under `set -eo pipefail` the stanza would abort an embed
# script on the intentional empty-PDH path instead of yielding an empty PDH.
# Watch item, not an assertion: if an embed site ever adopts pipefail, that is a
# stanza defect to fix in the stanza, not a harness assertion to add here.

# zsh: the same canonical text, run as a zsh script. Skipped when zsh is absent.
if command -v zsh >/dev/null 2>&1; then
  pdh=$( cd "$S11_DEV" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" zsh "$STANZA_SH" 2>&1 )
  assert_eq "WP11 zsh: cwd identity branch" "$pdh" "$S11_DEV"
  pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" zsh "$STANZA_SH" 2>&1 )
  assert_eq "WP11 zsh: decoy cwd falls through to the marketplace" "$pdh" "$S11_MP"
else
  echo "  skip WP11 zsh cases (zsh not installed)"
fi

# Mutation proof (CDT-348 acceptance: "mutating the _pr= branch makes a test
# fail"). Each mutant edits the canonical text, asserts the edit landed
# (stanza_subst returns 3 otherwise), reruns the scenario of the assertion
# above and requires a DIFFERENT result. A mutant that survives means the
# matching assertion above does not bite.
echo "== WP 1-11 stanza mutants (each must change the resolved PDH) =="
# Mutant-specific assert (deliberately NOT the shared assert_ne: the output
# names the surviving resolved value so a surviving mutant is diagnosable).
assert_mutant_ne() {
  local name="$1" got="$2" not_want="$3"
  if [ "$got" != "$not_want" ]; then
    PASS=$((PASS + 1)); echo "  ok  $name (mutant resolved [$got])"
  else
    FAIL=$((FAIL + 1)); echo "  FAIL $name: mutant survived, still resolved [$got]"; _pdt_fail_label "$name"
  fi
}
# M1: the _pr branch can never match (its -f test forced false).
S11_M1="$S11/mutant-pr-dead.sh"
stanza_subst "$S11_M1" '[ -f "$_pr/skills/plugin-dir.sh" ]' 'false' "$S11_SUB"
assert_rc "WP11 mutant M1 (_pr branch dead) applied" "$?" 0
pdh=$( cd "$S11_EMPTY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_M1" )
assert_mutant_ne "WP11 mutant M1: the _pr positive assertion bites" "$pdh" "$S11_ROOT"
# M2: the _pr branch accepts any existing $_pr, even the unsubstituted relative token.
S11_M2="$S11/mutant-pr-unguarded.sh"
stanza_subst "$S11_M2" '[ "${_pr#\$}" = "$_pr" ]' 'true'
assert_rc "WP11 mutant M2 (_pr unsubstituted-token guard removed) applied" "$?" 0
pdh=$( cd "$S11_LIT" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_MP" bash "$S11_M2" )
assert_mutant_ne "WP11 mutant M2: the literal-named-dir assertion bites" "$pdh" "$S11_MP"
# M3: the cwd branch loses its dev-team name check.
S11_M3="$S11/mutant-cwd-no-name.sh"
stanza_subst "$S11_M3" "grep -qF '\"name\": \"dev-team\"' .claude-plugin/plugin.json 2>/dev/null" 'true'
assert_rc "WP11 mutant M3 (cwd name check removed) applied" "$?" 0
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$S11_M3" )
assert_mutant_ne "WP11 mutant M3: the other-plugin control assertion bites" "$pdh" "$S11_CACHE"
S11_M4="$S11/mutant-cwd-no-pm.sh"
stanza_subst "$S11_M4" '[ -f agents/pm.md ] && ' ''
assert_rc "WP11 mutant M4 (cwd agents/pm.md test removed) applied" "$?" 0
mk_plugin_identity "$S11_DECOY" "dev-team" 0
rm -f "$S11_DECOY/agents/pm.md"
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash "$S11_M4" )
assert_mutant_ne "WP11 mutant M4: the no-agents/pm.md control assertion bites" "$pdh" "$S11_CACHE"
# M5 (CDT-238 AC2): branch 0 drops the `:-` default. This is the RED/GREEN pair
# for the set -u block above — M1..M4 mutate the `_pr` and cwd branches only, so
# without M5 a refactor of that block could delete the `:-` bite silently.
# RED: under `bash -u` with CLAUDE_PLUGIN_ROOT unset, the bare `${CLAUDE_PLUGIN_ROOT}`
# is an unbound-variable error inside the command substitution, so PDH is empty
# and stderr names the variable. GREEN: the unmutated text resolves $S11_CACHE
# with an empty stderr (asserted in the set -u block above).
S11_M5="$S11/mutant-b0no-n.sh"
stanza_subst "$S11_M5" '${CLAUDE_PLUGIN_ROOT:-}' '${CLAUDE_PLUGIN_ROOT}'
assert_rc "WP11 mutant M5 (branch-0 :- default dropped) applied" "$?" 0
pdh=$( cd "$S11_DECOY" && env -u CLAUDE_PLUGIN_ROOT HOME="$S11_HOME_CACHE" bash -u "$S11_M5" 2>"$S11/err-m5" )
assert_mutant_ne "WP11 mutant M5: the set -u branch-0 guard assertion bites" "$pdh" "$S11_CACHE"
assert_eq "WP11 mutant M5: the mutated run resolves empty, not merely different" "$pdh" ""
assert_contains "WP11 mutant M5: the failure names the unbound variable" "$(cat "$S11/err-m5")" "CLAUDE_PLUGIN_ROOT: unbound variable"

# --- WP 1-11 / CDT-265: hook-runtime bootstraps (same cwd hole, other text) ---
# The three hook-runtime bootstraps (transcript-mirror/hook-shim.sh, and the
# precompact-rescue and task-completed templates in init-orchestration/SKILL.md)
# are exempt from C5 byte-identity but, per SPEC-002, not from behaviour MUSTs.
# Each had `if [ -f skills/plugin-dir.sh ]; then PDH=$(pwd)`, so a consumer repo
# decoy was EXECUTED by the hook. The decoy below records that it ran; the
# hook must skip it unless the cwd has the dev-team identity. Each site is
# run, not grepped. The emitted hooks come from check-hook-templates.sh
# --extract (the single extractor CLI).
echo "== WP 1-11 hook-runtime bootstraps: cwd arm needs the dev-team identity =="
H11="$TMP/wp11-hooks"
rm_under_tmp "$H11"
mkdir -p "$H11/home"
H11_MARK="$H11/ran-marker"
CHT="$REPO_ROOT/skills/init-orchestration/check-hook-templates.sh"
# h11_decoy <dir> — a cwd whose skills/plugin-dir.sh records that it ran.
h11_decoy() {
  mkdir -p "$1/skills"
  printf '#!/usr/bin/env bash\nprintf x >> %q\nexit 3\n' "$H11_MARK" > "$1/skills/plugin-dir.sh"
}
# h11_ran — prints yes|no, then clears the marker.
h11_ran() {
  if [ -s "$H11_MARK" ]; then echo yes; else echo no; fi
  rm -f "$H11_MARK"
}
# The full cwd-arm condition, as a fixed string. A prefix match is not enough: a
# site that drops `[ -f agents/pm.md ] &&` (or the name grep) still starts with
# `if [ -f skills/plugin-dir.sh`. Each site must hold the whole fragment once.
H11_FRAG="if [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '\"name\": \"dev-team\"' .claude-plugin/plugin.json 2>/dev/null; then"
bash "$CHT" --extract precompact-rescue > "$H11/precompact-rescue.sh" 2>/dev/null
assert_eq "WP11 hooks: precompact-rescue template holds the full identity-checked cwd arm once" "$(grep -cF -- "$H11_FRAG" "$H11/precompact-rescue.sh" || true)" "1"
bash "$CHT" --extract task-completed 2>/dev/null \
  | awk '/^_emit_task_complete\(\) \{$/ { f = 1 } f { print } f && /^\}$/ { exit }' > "$H11/emit-task-complete.sh"
assert_eq "WP11 hooks: task-completed _emit_task_complete holds the full identity-checked cwd arm once" "$(grep -cF -- "$H11_FRAG" "$H11/emit-task-complete.sh" || true)" "1"
assert_eq "WP11 hooks: hook-shim.sh holds the full identity-checked cwd arm once" "$(grep -cF -- "$H11_FRAG" "$REPO_ROOT/skills/transcript-mirror/hook-shim.sh" || true)" "1"
h11_run_shim()     { ( cd "$1" && env -i PATH="$PATH" HOME="$H11/home" bash "$REPO_ROOT/skills/transcript-mirror/hook-shim.sh" </dev/null >/dev/null 2>&1 ); }
h11_run_rescue()   { ( cd "$1" && env -i PATH="$PATH" HOME="$H11/home" bash "$H11/precompact-rescue.sh" </dev/null >/dev/null 2>&1 ); }
h11_run_emit()     { ( cd "$1" && env -i PATH="$PATH" HOME="$H11/home" TASK_ID=1 bash -c '. "$1"; _emit_task_complete' _ "$H11/emit-task-complete.sh" </dev/null >/dev/null 2>&1 ); }
for h11_site in shim rescue emit; do
  H11_CWD="$H11/cwd-$h11_site"
  h11_decoy "$H11_CWD"
  rm -f "$H11_MARK"
  "h11_run_$h11_site" "$H11_CWD"
  assert_eq "WP11 hooks ($h11_site): a consumer-repo decoy plugin-dir.sh is not executed" "$(h11_ran)" "no"
  mk_plugin_identity "$H11_CWD"
  "h11_run_$h11_site" "$H11_CWD"
  assert_eq "WP11 hooks ($h11_site): a dev-team cwd (identity present) is still used" "$(h11_ran)" "yes"
  mk_plugin_identity "$H11_CWD" "other-plugin" 1
  "h11_run_$h11_site" "$H11_CWD"
  assert_eq "WP11 hooks ($h11_site): control, agents/pm.md + plugin.json named other-plugin is skipped" "$(h11_ran)" "no"
  # Control for the file test: plugin.json names dev-team but agents/pm.md is missing.
  mk_plugin_identity "$H11_CWD" "dev-team" 0
  rm -f "$H11_CWD/agents/pm.md"
  "h11_run_$h11_site" "$H11_CWD"
  assert_eq "WP11 hooks ($h11_site): control, plugin.json dev-team without agents/pm.md is skipped" "$(h11_ran)" "no"
done

# --- WP 1-11: tree-wide stanza sync --------------------------------------------
# Every caller-site emission must be the identity-checked canonical text (SPEC-002
# byte-identity, leading whitespace aside), and none may keep the old cwd
# branch. SPEC-021 C5 (check-skill-bash.sh) is the general gate; this pins the
# WP 1-11 change inside the suite the ACs name. The skill-lint fixtures hold
# deliberately drifted copies and the harness holds quoted examples, so both are
# excluded; specs/ holds the canonical itself.
echo "== WP 1-11 tree: every stanza emission is the identity-checked canonical =="
canon_line=$(grep '^PDH=\$( {' "$STANZA_SH")
# stanza_variants — distinct emission lines after the leading-whitespace strip.
stanza_variants() { sed 's/^[[:space:]]*//' | sort -u; }
emitted=$( cd "$REPO_ROOT" && grep -rhF --exclude-dir=fixtures --exclude=plugin-dir-test.sh \
  'PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ]' agents commands skills docs AGENTS.md )
emitted_n=$(printf '%s\n' "$emitted" | awk 'NF { n++ } END { print n + 0 }')
if [ "$emitted_n" -gt 50 ]; then
  PASS=$((PASS + 1)); echo "  ok  WP11 tree: found $emitted_n stanza emissions (predicate is not vacuous)"
else
  FAIL=$((FAIL + 1)); echo "  FAIL WP11 tree: only $emitted_n stanza emissions found — predicate or scan roots rotted"; _pdt_fail_label "WP11 tree: only $emitted_n stanza emissions found"
fi
variants=$(printf '%s\n' "$emitted" | stanza_variants)
assert_eq "WP11 tree: all emissions are one variant, equal to the SPEC-002 canonical" "$variants" "$canon_line"
# Planted negative controls: the predicate must see a drifted line, and the old text.
drifted=$(printf '%s' "$canon_line" | sed 's|agents/pm\.md|agents/other.md|')
assert_eq "WP11 tree control: a drifted emission yields a second variant" \
  "$(printf '%s\n%s\n' "$canon_line" "$drifted" | stanza_variants | awk 'END { print NR }')" "2"
assert_eq "WP11 tree: no emission keeps the old cwd branch" \
  "$(printf '%s\n' "$emitted" | grep -cF '{ [ -f skills/plugin-dir.sh ] && pwd; }' || true)" "0"
assert_eq "WP11 tree control: the old-branch predicate matches the drifted skill-lint fixture" \
  "$(grep -cF '{ [ -f skills/plugin-dir.sh ] && pwd; }' "$REPO_ROOT/skills/skill-lint/fixtures/c5-pdh-drift.md" || true)" "2"

# --- WP 7-02 tree: one stanza per caller file; later fences carry the root -----
# CDT-288 [R4.1]: the canonical stanza is emitted once per caller file (the
# first $PDH fence), which also prints the root to stderr; every later fence of
# the same file assigns PDH="${PDH:-<PDH>}" session state instead of re-emitting
# the stanza. Managed-include partial files and their region bodies are exempt:
# a region body must equal its partial byte-for-byte (agent-memory
# sync-includes), so both keep whatever stanza count the partial itself holds.
# The classifier below is the same two-pass shape the WP11 block uses: region
# bounds are collected before stanza lines are classified.
wp7_partials=$(cd "$REPO_ROOT" && grep -rh '^<!-- include: ' commands skills agents 2>/dev/null \
  | sed 's/^<!-- include: //; s/ agent=.*//' | sort -u)
wp7_scan=$(cd "$REPO_ROOT" && find commands skills agents \( -name '*.md' -o -name '*.sh' \) 2>/dev/null \
  | grep -v '/fixtures/' | grep -v '^skills/plugin-dir-test.sh$' \
  | grep -v '^skills/skill-lint/test.sh$' | grep -v '^skills/spec-tooling/wp-5-07-editorial-test.sh$' | sort)
wp7_violations=""
wp7_carry_no_stanza=""
wp7_carry_no_echo=""
for f in $wp7_scan; do
  # grep -qxFx, not a multi-line case pattern: bash 3.2 cannot parse a case
  # pattern whose quotes close across the embedded newlines.
  if printf '%s\n' "$wp7_partials" | grep -qxFx "$f"; then continue; fi
  [ -f "$REPO_ROOT/$f" ] || continue
  awk -v F="$f" '
    /^<!-- include:/ {open[++n]=NR}
    /^<!-- \/include/ {close_[n]=NR}
    { line[NR]=$0 }
    /PDH=\$\( \{/ { st[++s]=NR }
    /PDH="\$\{PDH:-<PDH>\}"/ { c=1 }
    /printf .PDH=%s\\n. "\$PDH" >\&2/ { e=1 }
    END {
      if (!c) exit 0
      anchor=0
      for (j=1;j<=s;j++) { ins=0
        for (i=1;i<=n;i++) if (st[j]>open[i] && st[j]<close_[i]) ins=1
        if (!ins) anchor=1
      }
      if (!anchor) print F ": carry without a free stanza anchor"
      else if (!e) print F ": carry without the stanza fence printing the root"
    }' "$REPO_ROOT/$f" >> "$TMP/wp7.warn" 2>/dev/null || true
  awk -v F="$f" '
    /^<!-- include:/ {open[++n]=NR}
    /^<!-- \/include/ {close_[n]=NR}
    { line[NR]=$0 }
    /PDH=\$\( \{/ { st[++s]=NR }
    END {
      cnt=0
      for (j=1;j<=s;j++) { ins=0
        for (i=1;i<=n;i++) if (st[j]>open[i] && st[j]<close_[i]) ins=1
        if (!ins) cnt++
      }
      if (cnt>1) print F ":" cnt
    }' "$REPO_ROOT/$f" >> "$TMP/wp7.multi" 2>/dev/null || true
done
[ -f "$TMP/wp7.multi" ] && wp7_multi=$(sort -t: -k2,2rn "$TMP/wp7.multi" | tr '\n' ' ') || wp7_multi=""
assert_eq "WP7 tree: no caller file emits the stanza in more than one non-region fence" "$wp7_multi" ""
[ -f "$TMP/wp7.warn" ] && wp7_warn=$(tr '\n' '|' < "$TMP/wp7.warn") || wp7_warn=""
assert_eq "WP7 tree: every carrying file keeps a free stanza anchor that prints the root" "$wp7_warn" ""
# Control: the classifier must bite — a file text with a carry and no stanza
# anchor is flagged, and a plain stanza-only text is not.
wp7_ctl=$(printf 'PDH="${PDH:-<PDH>}"   # session root\n' | awk -v F="synthetic.md" '
    /PDH=\$\( \{/ { s++ }
    /PDH="\$\{PDH:-<PDH>\}"/ { c=1 }
    END { if (c && !s) print F ": carry without a free stanza anchor"; else print "clean" }')
assert_eq "WP7 tree control: a carry without a stanza anchor is flagged" "$wp7_ctl" "synthetic.md: carry without a free stanza anchor"
wp7_ctl2=$(printf 'PDH=$( { x } )\n' | awk '/PDH=\$\( \{/ { s++ } /PDH="\$\{PDH:-<PDH>\}"/ { c=1 } END { if (c && !s) print "flagged"; else print "clean" }')
assert_eq "WP7 tree control: a stanza-only file stays clean" "$wp7_ctl2" "clean"
rm -f "$TMP/wp7.multi" "$TMP/wp7.warn"

# --- CDT-502-C5 tree: every later-fence wrapper emission is the partial ------
# The managed partial skills/lib/pdh-later-fence.sh is the byte SoT for the
# second canonical text. After the leading-whitespace strip, sort -u over every
# wrapper line in the tree must yield EXACTLY ONE variant equal to the
# partial's own line — the later-fence mirror of the WP 1-11 stanza gate above.
echo "== CDT-502-C5 tree: later-fence wrapper emissions are one variant =="
PARTIAL="$REPO_ROOT/skills/lib/pdh-later-fence.sh"
if [ -f "$PARTIAL" ]; then
  PASS=$((PASS + 1)); echo "  ok  managed partial exists"
else
  FAIL=$((FAIL + 1)); echo "  FAIL managed partial missing: $PARTIAL"; _pdt_fail_label "managed partial missing"
fi
wrapper_matches=$( cd "$REPO_ROOT" && grep -rnF 'PDH="${PDH:-$(' agents commands skills docs AGENTS.md 2>/dev/null \
  | grep -v 'skill-lint/fixtures/' | grep -v '^skills/plugin-dir-test.sh:' \
  | grep -v '^skills/skill-lint/lint.py:' || true )
# lint.py is excluded above: it QUOTES the wrapper shape in its C5 second-class
# comment and regex, exactly as this harness quotes the discovery predicate.
wrapper_n=$(printf '%s\n' "$wrapper_matches" | awk 'NF { n++ } END { print n + 0 }')
if [ "$wrapper_n" -gt 0 ]; then
  PASS=$((PASS + 1)); echo "  ok  C5 later class: found $wrapper_n wrapper emission line(s) (predicate is not vacuous)"
else
  FAIL=$((FAIL + 1)); echo "  FAIL C5 later class: zero wrapper emissions found — predicate or scan roots rotted"; _pdt_fail_label "C5 later class: zero wrapper emissions found"
fi
partial_line=$(grep -m1 '^PDH="' "$PARTIAL" | sed 's/^[[:space:]]*//')
wrapper_variants=$(printf '%s\n' "$wrapper_matches" | cut -d: -f3- | sed 's/^[[:space:]]*//' | sort -u | awk 'NF')
assert_eq "C5 later class: all wrapper emissions are one variant, equal to the partial" "$wrapper_variants" "$partial_line"

# --- CDT-508: the edge install channel (dev-team-edge) ------------------------
# The tier-3 cache arm and the tier-4 find glob hardcoded the dev-team slug; an
# edge-only install (~/.claude/plugins/cache/cold-dark-void/dev-team-edge/<VER>/)
# answered `file <rel>` with exit 3. Both channels now rank together: highest
# <VER> wins across both; equal <VER> prefers dev-team (the CDT-508 lock).
echo "== CDT-508 edge install channel (dev-team-edge) =="
rm_under_tmp "$TMP/home"
EDGE_VER_ROOT="$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/9.9.9"
mkdir -p "$EDGE_VER_ROOT/skills"
: > "$EDGE_VER_ROOT/skills/plugin-dir.sh"
printf 'edge-probe\n' > "$EDGE_VER_ROOT/skills/.pdh-edge-probe"

# 1. plugin-dir.sh CLI: an edge-only layout resolves file + root
#    (RED pre-CDT-508: exit 3).
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/.pdh-edge-probe )
assert_rc "CDT-508 edge-only file rc" "$?" 0
assert_eq "CDT-508 edge-only file path" "$out" "$EDGE_VER_ROOT/skills/.pdh-edge-probe"
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" root )
assert_rc "CDT-508 edge-only root rc" "$?" 0
assert_eq "CDT-508 edge-only root" "$out" "$EDGE_VER_ROOT"

# 2. The canonical stanza (first text) resolves the edge-only layout.
pdh=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH" )
assert_eq "CDT-508 stanza resolves the edge-only layout" "$pdh" "$EDGE_VER_ROOT"

# 3. The second canonical text (the managed partial) resolves it too — and a
#    non-empty carried PDH is used unchanged (no existence re-check).
SECOND_SH="$TMP/second-text.sh"
{ cat "$PARTIAL"; printf 'printf %%s "$PDH"\n'; } > "$SECOND_SH"
pdh=$( cd "$FOREIGN" && env -u PDH -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$SECOND_SH" )
assert_eq "CDT-508 second text resolves the edge-only layout" "$pdh" "$EDGE_VER_ROOT"
pdh=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT PDH="/pdh-carried-stale" HOME="$TMP/home" bash "$SECOND_SH" )
assert_eq "CDT-508 second text uses a non-empty carried PDH unchanged" "$pdh" "/pdh-carried-stale"

# 4. Equal-VER lock: dev-team beats dev-team-edge at the same <VER>.
rm_under_tmp "$TMP/home"
mkdir -p "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/5.0.0/skills" \
         "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/5.0.0/skills"
: > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/5.0.0/skills/plugin-dir.sh"
: > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/5.0.0/skills/plugin-dir.sh"
printf 'dt\n' > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/5.0.0/skills/.pdh-edge-probe"
printf 'edge\n' > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/5.0.0/skills/.pdh-edge-probe"
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/.pdh-edge-probe )
assert_contains "CDT-508 equal-VER lock prefers dev-team" "$out" "/cache/cold-dark-void/dev-team/5.0.0/"
pdh=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH" )
assert_eq "CDT-508 equal-VER lock: stanza prefers dev-team" "$pdh" "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/5.0.0"

# 5. Highest <VER> across channels (tier 3), and tier 4 falls through to the
#    edge channel when the winning version dir lacks the file.
rm_under_tmp "$TMP/home"
mkdir -p "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/1.0.0/skills" \
         "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/9.9.9/skills"
printf 'lo\n' > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/1.0.0/skills/.pdh-edge-probe"
printf 'hi\n' > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/9.9.9/skills/.pdh-edge-probe"
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/.pdh-edge-probe )
assert_contains "CDT-508 highest VER across channels (edge 9.9.9 beats dev 1.0.0)" "$out" "/dev-team-edge/9.9.9/"
rm_under_tmp "$TMP/home"
mkdir -p "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/9.9.9/skills" \
         "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/1.0.0/skills"
: > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/9.9.9/skills/plugin-dir.sh"
: > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/1.0.0/skills/plugin-dir.sh"
printf 't4\n' > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team-edge/1.0.0/skills/.pdh-edge-probe"
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/.pdh-edge-probe )
assert_rc "CDT-508 tier-4 edge fallthrough rc" "$?" 0
assert_contains "CDT-508 tier-4 falls through to the edge channel" "$out" "/dev-team-edge/1.0.0/"

# 6. Negative control: a dev-team-only layout resolves unchanged.
rm_under_tmp "$TMP/home"
mkdir -p "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/2.0.0/skills"
printf 'dt-only\n' > "$TMP/home/.claude/plugins/cache/cold-dark-void/dev-team/2.0.0/skills/.pdh-edge-probe"
out=$( cd "$FOREIGN" && env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$LIB" file skills/.pdh-edge-probe )
assert_contains "CDT-508 negative control: dev-team-only layout unchanged" "$out" "/dev-team/2.0.0/"

# --- CDT-233 T7 V1: stale-cache delegation falsification (permanent negative
# proof). A pre-CDT-166 build (its whole body is the forbidden full-path
# find|sort-V|tail arm) sits at a lexically-higher slug carrying a STALE
# lower version; the correct root sits at cold-dark-void carrying a HIGHER
# version. This is the honest, executable form of the SPEC-002 CDT-233
# verdict: an old copy resolves itself, a find-any bootstrap can reach it,
# and only the canonical stanza does not.
#
# ORDERING CONSTRAINT: this V1/V2 block (through end of file) wipes
# $TMP/home wholesale and overwrites $STALE_ROOT's plugin-dir.sh in place —
# safe ONLY because nothing after it reads $TMP/home, $STALE_ROOT, or
# $GOOD_ROOT. This block MUST remain the LAST thing in this file. If you add
# a new section below it, either move that section above this one or give
# it its own $TMP subdirectory instead of reusing $TMP/home.
echo "== CDT-233 T7 V1: stale-cache delegation (permanent negative proof) =="
rm_under_tmp "$TMP/home"
CACHE_233="$TMP/home/.claude/plugins/cache"
STALE_ROOT="$CACHE_233/zzz-other/dev-team/1.0.0"
GOOD_ROOT="$CACHE_233/cold-dark-void/dev-team/2.0.0"
mkdir -p "$STALE_ROOT/skills" "$GOOD_ROOT/skills"

# Pre-CDT-166 build. The glob is spelled LITERALLY, inline in the `find`
# invocation below — deliberately NOT composed from variables. SPEC-002's
# glob-in-variable flip test (the B1 falsification) is only meaningful if
# THIS file is never carved out of it: excluding plugin-dir-test.sh, or
# hiding the glob behind a variable to dodge the CDT-234 discovery
# predicate's own count, would be exactly the "loosen the predicate to
# chase a clean number" move SPEC-002 forbids. This literal line is
# therefore also the first in-tree instance of the SPEC-021/SPEC-002
# discovery predicate's shape, moves the audit-chain numbers printed below
# (a dated measurement, not the gated contract — only EXPECTED_RESOLVER_COUNT
# is gated), and is correctly excluded from the resolver count via the
# existing "harness self" mechanical exclusion, not via a new carve-out.
cat > "$STALE_ROOT/skills/plugin-dir.sh" <<'PRECDT166EOF'
#!/usr/bin/env bash
find ~/.claude/plugins/cache -path '*/dev-team/*/skills/plugin-dir.sh' 2>/dev/null | sed 's/-pre\./~pre./' | sort -V | tail -1 | sed 's/~pre\./-pre./' | xargs -r dirname | xargs -r dirname
PRECDT166EOF

# Correct root: a real copy of the current script.
cp "$LIB" "$GOOD_ROOT/skills/plugin-dir.sh"

# Assertion 1: the stale copy answers authoritatively for ITSELF, and it is
# the wrong root (lexically-higher slug beats an actually-higher version —
# the CDT-166 defect this build predates).
#
# Reach boundary (CDT-240; CDT-234 G3 precedent: write the boundary down).
# The script V1.1 runs is the pre-CDT-166 stub the heredoc below writes into
# $STALE_ROOT — this harness authors the fixture, so NO product code executes
# and no mutation of skills/plugin-dir.sh can fail V1.1. It is a permanent
# negative proof of the DEFECT's shape, not a check on the product. The
# product-graded assertions in this block are V1.3, V1.4 and V2.
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STALE_ROOT/skills/plugin-dir.sh"
)
assert_eq "T7-V1.1 stale pre-CDT-166 copy resolves itself (wrong root)" "$out" "$STALE_ROOT"

# Assertion 2: a find-any-then-delegate bootstrap — the mechanism CDT-232
# rejected — reaches the same stale root. MUST be `sort | tail -1`, NEVER
# `head -1`: `find` order is readdir order, not stable across filesystems
# (observed landing on cold-dark-void FIRST on ext4 here, which would make
# `head -1` pass this assertion for the wrong reason). `sort | tail -1` is
# also the honest model of the forbidden pre-CDT-166 spelling: lexically-
# highest path wins, not highest version.
#
# Reach boundary (CDT-240; CDT-234 G3 precedent: write the boundary down).
# The pipeline below is composed in THIS harness: it runs find/sort/tail/
# xargs over the fixture tree and never invokes skills/plugin-dir.sh, so no
# mutation of the product can fail V1.2. It is a permanent negative proof
# that the rejected delegation mechanism reaches the stale root, not a check
# on the product.
readdir_order=$(find "$CACHE_233" -name plugin-dir.sh 2>/dev/null)
find_any=$(printf '%s\n' "$readdir_order" | sort | tail -1 | xargs -r dirname | xargs -r dirname)
assert_eq "T7-V1.2 find-any-then-delegate (sort|tail -1) reaches stale root" "$find_any" "$STALE_ROOT"
# Diagnostic only (not counted in PASS/FAIL): shows whether readdir order on
# THIS filesystem would have let a `head -1` model pass for the wrong reason.
if printf '%s\n' "$readdir_order" | head -1 | grep -qF "$GOOD_ROOT"; then
  echo "  info T7-V1.2 readdir order put cold-dark-void first here — head -1 would have been a false pass (this is why sort|tail -1 is required, not order-dependent)"
else
  echo "  info T7-V1.2 readdir order did not put cold-dark-void first this run (still using sort|tail -1, not order-dependent)"
fi

# Assertion 3: the canonical stanza extracted from SPEC-002 at runtime — the
# same $STANZA_SH used throughout this harness, never a hand-copy — resolves
# the CORRECT, higher-versioned root instead.
pdh=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STANZA_SH"
)
assert_eq "T7-V1.3 canonical stanza resolves correct root, not stale" "$pdh" "$GOOD_ROOT"

# Assertion 4 (honest counter-nuance, recorded not hidden): a MODERN copy
# planted at the SAME stale path self-corrects to cold-dark-void. Here VER
# decides outright — path_ver_pick (skills/plugin-dir.sh:65-78) sorts
# `-k1,1V` on the <VER> segment first, and 2.0.0 > 1.0.0 regardless of slug,
# so the equal-VER tie-break key (`-k2,2n`, the CDT-508 channel rank:
# dev-team 2 > dev-team-edge 1 > other 0) never executes in this fixture and
# V1.4 asserts NOTHING about it — delete `-k2,2n` from path_ver_pick and no V1
# assertion moves (CDT-240 reach boundary). The equal-VER tie-break is covered
# by CDT-232's `stanza equal-VER prefers cold-dark-void` (with the CDT-166
# product-CLI pair `CDT-166 equal-VER …`) and the channel lock by CDT-508's
# `CDT-508 equal-VER lock prefers dev-team`, not here. The load-bearing fact
# V1.4 does prove is LOCATION-INDEPENDENCE: plugin-dir.sh reads no
# $0/BASH_SOURCE anywhere in its resolution logic, so a modern copy answers the
# same way regardless of which path on disk happens to be executing it. That is
# the strongest argument against the verdict: you cannot tell a stale copy from
# a modern one by path alone, only by running it. V2 below is what proves argv
# cannot be trusted to tell them apart either.
cp "$LIB" "$STALE_ROOT/skills/plugin-dir.sh"
out=$(
  cd "$FOREIGN" &&
  env -u CLAUDE_PLUGIN_ROOT HOME="$TMP/home" bash "$STALE_ROOT/skills/plugin-dir.sh" root
)
assert_eq "T7-V1.4 (honest limitation) modern copy at stale path self-corrects to correct root" "$out" "$GOOD_ROOT"

# --- CDT-233 T7 V2: re-open tripwire for Q1(c) (@pm AC-D) -------------------
# This is a TRIPWIRE, not a prohibition: it does not forbid hardening argv
# on `plugin-dir.sh root`; it forbids hardening argv while leaving this
# SPEC-002 CDT-233 verdict standing on the opposite assumption. Today,
# `main()`'s `case "$sub"` matches on $1 only and cmd_root ignores "$@"
# entirely, so an unknown trailing flag is silently accepted and rc stays 0
# — which is the same shape as an older copy silently accepting a version
# tag it does not understand and answering with a stale root.
#
# Reach (CDT-240 AC1): the verdict's mechanism is `main()`'s dispatch, not one
# subcommand, so the contract is asserted on `root`, `file` AND `dir`.
# cmd_file/cmd_dir consume only the argv they need, so all three ignore a
# trailing tag today; hardening the `file` path alone while the verdict stands
# is the drift the `root`-only tripwire could not see.
# Reach (CDT-240 AC2): "silently" is asserted too — stderr MUST be empty. A
# build that WARNS on the unknown flag and still exits 0 keeps an exit-code
# check green while the verdict's word stops being true.
echo "== CDT-233 T7 V2: re-open tripwire (@pm AC-D) =="
V2_ERR="$TMP/v2-stderr"
: > "$V2_ERR"
v2_out=$(bash "$REPO_ROOT/skills/plugin-dir.sh" root --pdh-contract=2 2>"$V2_ERR")
v2_rc=$?
v2_err=$(cat "$V2_ERR")
if [ "$v2_rc" -eq 0 ] && [ -n "$v2_out" ]; then
  PASS=$((PASS + 1))
  echo "  ok  T7-V2 plugin-dir.sh root --pdh-contract=2 exits 0 with a root (verdict's premise holds)"
else
  FAIL=$((FAIL + 1))
  echo "  FAIL T7-V2 plugin-dir.sh now rejects unknown flags. SPEC-002 CDT-233 Q1(c) rests on the opposite"
  _pdt_fail_label "T7-V2 plugin-dir.sh now rejects unknown flags"
  echo "       (an older copy silently accepts a version tag and answers rc 0 with a stale root)."
  echo "       Re-open the versioned-bootstrap-contract question or update the verdict."
fi
assert_eq "T7-V2 plugin-dir.sh root --pdh-contract=2 is silent (stderr empty)" "$v2_err" ""

# v2_contract <label> <argv…> — the same contract on another subcommand:
# rc 0, a non-empty resolved path, nothing on stderr. Run from $REPO_ROOT so
# the dev-checkout tier answers — the copy under test, on any host.
v2_contract() {
  local _label="$1"; shift
  local _out _err _rc
  _out=$( cd "$REPO_ROOT" && bash "$REPO_ROOT/skills/plugin-dir.sh" "$@" 2>"$V2_ERR" )
  _rc=$?
  _err=$(cat "$V2_ERR")
  assert_rc "$_label exits 0 (verdict's premise holds)" "$_rc" 0
  assert_ne "$_label prints a non-empty resolved path" "$_out" ""
  assert_eq "$_label is silent (stderr empty)" "$_err" ""
}
v2_contract "T7-V2 plugin-dir.sh file skills/plugin-dir.sh --pdh-contract=2" \
  file skills/plugin-dir.sh --pdh-contract=2
v2_contract "T7-V2 plugin-dir.sh dir skills/plugin-dir.sh --pdh-contract=2" \
  dir skills/plugin-dir.sh --pdh-contract=2

echo
echo "PASS=$PASS FAIL=$FAIL"
# A failing run's labels print here so they land inside the runner's 20-line
# tail window (the inline FAIL lines sit too far above it to be shown).
if [ "$FAIL" -ne 0 ]; then
  printf 'FAILED CHECKS:\n%b' "$FAILED_LABELS"
  exit 1
fi
exit 0
