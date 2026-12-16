#!/usr/bin/env bash
# skills/lib/fixture-default-branch-test.sh — SPEC-053 gate: fixtures declare
# their initial branch. Two halves:
#   static  — no `.sh` file under skills/ or tools/ runs `git init` without an
#             explicit `-b <name>` (working-tree and --bare forms).
#   dynamic — reproduces the `cdtci` environment on any host: GIT_CONFIG_GLOBAL
#             points at a config that sets init.defaultBranch = main, then the
#             two suites that went red there (SPEC-053 Failure 1) must pass.
# The gate never touches the host: it writes no git config anywhere, so the
# defect class stays catchable on a clean runner (SPEC-053 AC5).
# Run: bash skills/lib/fixture-default-branch-test.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
# shellcheck source=../../tests/lib/hermetic.sh
. "$HERE/../../tests/lib/hermetic.sh"
hermetic_init

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL %s — %s\n' "$1" "$2"; }

assert_eq() {
  local name="$1" want="$2" got="$3"
  if [ "$want" = "$got" ]; then pass "$name"; else fail "$name" "want='$want' got='$got'"; fi
}

WORK="$HERMETIC_ROOT/work"
mkdir -p "$WORK"
SELF_NAME=${0##*/}
SELF_REL="skills/lib/$SELF_NAME"

# --- the matcher ------------------------------------------------------------
# A line carries a `git init` invocation when a whitespace-separated `git`
# token is followed, inside the same command unit (`&&`, `||`, `;`, `|`, and
# subshell parens / brace groups are unit boundaries), by `init` — after any git
# global options (`-C <path>`, `-c k=v`, `--git-dir=…`, …), so the
# `git -C "$REPO" init` shape counts and `git commit -q -m init` does not.
# Quote-aware comment stripping keeps `echo "FAIL: git init"` and prose
# comments out of the population: a token inside quotes never equals the bare
# words `git` / `init`.
AWK_PROG="$WORK/bare-init.awk"
cat > "$AWK_PROG" <<'EOS'
function strip_comment(line,  i, c, sq, dq, out, n) {
  n = length(line); sq = 0; dq = 0; out = ""
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1)
    if (c == "'" && dq == 0) { sq = 1 - sq; out = out c; continue }
    if (c == "\"" && sq == 0) { dq = 1 - dq; out = out c; continue }
    if (c == "#" && sq == 0 && dq == 0 && (i == 1 || substr(line, i - 1, 1) ~ /[ \t]/)) break
    out = out c
  }
  return out
}
BEGIN { found = 0 }
{
  line = strip_comment($0)
  gsub(/[(){}]/, " ", line)
  n = split(line, units, /&&|\|\||[;&|]/)
  for (u = 1; u <= n; u++) {
    m = split(units[u], tk, /[ \t]+/)
    for (i = 1; i <= m; i++) {
      if (tk[i] != "git") continue
      k = i + 1
      while (k <= m) {
        t = tk[k]
        if (t == "-C" || t == "-c") { k += 2; continue }
        if (t ~ /^--(exec-path|git-dir|work-tree|namespace|config-env|super-prefix)=/) { k++; continue }
        if (t == "--git-dir" || t == "--work-tree" || t == "--exec-path" || t == "--namespace") { k += 2; continue }
        if (t == "--bare" || t == "--no-pager" || t == "--no-optional-locks" || t == "--literal-pathspecs") { k++; continue }
        break
      }
      if (k > m || tk[k] != "init") continue
      named = 0
      for (j = k + 1; j <= m; j++) {
        if (tk[j] == "-b" && j < m && substr(tk[j + 1], 1, 1) != "-") named = 1
        if (tk[j] ~ /^--initial-branch=.+/) named = 1
      }
      if (named == 0) { printf "%s:%d: %s\n", FILENAME, FNR, $0; found++ }
      break
    }
  }
}
END { exit (found > 0 ? 1 : 0) }
EOS

# Negative controls: the matcher fires on each planted bare-init shape (plain,
# `git -C <dir> init`, subshell form) and stays silent on the explicit and
# non-invocation shapes, so a green static half is not a vacuous pass.
cat > "$WORK/pos-a.sh" <<'EOS'
git init -q "$REPO"
EOS
cat > "$WORK/pos-b.sh" <<'EOS'
  git -C "$REPO" init -q . || { echo "FAIL: git init"; exit 1; }
EOS
cat > "$WORK/pos-c.sh" <<'EOS'
( cd "$d" && git init -q && git add -A )
EOS
cat > "$WORK/pos-d.sh" <<'EOS'
git init -q --bare "$rd"
EOS
cat > "$WORK/pos-e.sh" <<'EOS'
git -c user.name=t -c user.email=t@t init -q "$REPO"
EOS
cat > "$WORK/pos-f.sh" <<'EOS'
git init -q "$X" || { echo "FAIL: git init" >&2; exit 1; }
EOS
cat > "$WORK/neg-a.sh" <<'EOS'
git init -q -b master "$REPO"
git init -q -b master --bare "$rd"
git -C "$d" init -q -b main
git init -q --initial-branch=master "$REPO"
EOS
cat > "$WORK/neg-b.sh" <<'EOS'
# a comment about git init in prose
git commit -q -m init
echo "FAIL: git init" >&2
git -C "$REPO" add -A  # nothing inits here
EOS

pos_hits=$(LC_ALL=C awk -f "$AWK_PROG" "$WORK"/pos-*.sh 2>/dev/null | wc -l | tr -d ' ')
assert_eq "matcher control: the 6 planted bare-init shapes are detected" "6" "$pos_hits"
if LC_ALL=C awk -f "$AWK_PROG" "$WORK"/neg-*.sh >/dev/null 2>&1; then
  pass "matcher control: explicit -b / --initial-branch / echo-text / comment forms are clean"
else
  fail "matcher control: explicit -b / --initial-branch / echo-text / comment forms are clean" \
    "$(LC_ALL=C awk -f "$AWK_PROG" "$WORK"/neg-*.sh 2>/dev/null | LC_ALL=C head -5)"
fi

# --- the pool ---------------------------------------------------------------
# Every .sh under skills/ and tools/ that git sees (committed plus
# untracked-not-ignored) — the same file set tools/run-all-tests.sh discovers.
# Test-support scripts are in scope, not only files named test*.sh: they create
# fixture repos too (SPEC-053 Scope notes). This suite is the one exclusion:
# it plants bare-init fixtures on purpose as its own negative control, and the
# controls above are what prove the matcher reads them.
SCAN="$WORK/scan-list.txt"
HITS="$WORK/bare-init-hits.txt"
# This file self-excludes by its one exact path (no glob): its planted negative controls are allowed bare `git init` lines — DRIVER-RULING-848-SHIP-1.
git -C "$ROOT" ls-files -z --cached --others --exclude-standard -- skills tools 2>/dev/null \
  | LC_ALL=C tr '\0' '\n' | LC_ALL=C grep -E '\.sh$' \
  | LC_ALL=C grep -vxF "$SELF_REL" | LC_ALL=C sort > "$SCAN"
scan_count=$(wc -l < "$SCAN" | tr -d ' ')
if [ "$scan_count" -gt 0 ]; then
  pass "pool: $scan_count .sh files under skills/ and tools/"
else
  fail "pool: .sh files under skills/ and tools/" "empty file list (git ls-files failed?)"
fi
if LC_ALL=C grep -q '^skills/council/test-deferred-claims\.sh$' "$SCAN"; then
  pass "pool: includes skills/council/test-deferred-claims.sh (the pool is not empty-by-accident)"
else
  fail "pool: includes skills/council/test-deferred-claims.sh (the pool is not empty-by-accident)" "not listed"
fi
if LC_ALL=C grep -q '[[:space:]]' "$SCAN"; then
  fail "pool: no spaced paths (xargs/awk argv safety)" "$(LC_ALL=C grep '[[:space:]]' "$SCAN" | LC_ALL=C head -3)"
else
  pass "pool: no spaced paths (xargs/awk argv safety)"
fi

# --- AC1 static half: no bare init in the pool ------------------------------
: > "$HITS"
if [ "$scan_count" -gt 0 ]; then
  # BSD xargs reads the list from stdin and appends it as argv (no GNU -a).
  LC_ALL=C xargs awk -f "$AWK_PROG" < "$SCAN" > "$HITS" 2>/dev/null
fi
hits=$(wc -l < "$HITS" | tr -d ' ')
if [ "$hits" = "0" ]; then
  pass "AC1: no bare git init in the pool (every git init names its branch)"
else
  fail "AC1: bare git init without an explicit -b" "$hits line(s)"
  LC_ALL=C head -20 "$HITS"
  printf '  ... add -b master (or -b main where the test deliberately exercises main)\n'
fi

# The `git <wrapper> init` shape is invisible to the token matcher above (the
# wrapper function name is not the `git` token), so wrapper fixture inits are
# pinned by name over the same pool.
: > "$WORK/wrap-hits.txt"
if [ "$scan_count" -gt 0 ]; then
  LC_ALL=C xargs grep -En '[A-Za-z_][A-Za-z0-9_]*_git[[:space:]]+(-C[[:space:]]+[^[:space:]]+)?[[:space:]]+init([[:space:]]|$)' \
    < "$SCAN" >> "$WORK/wrap-hits.txt" 2>/dev/null
fi
LC_ALL=C grep -v -- ' -b ' "$WORK/wrap-hits.txt" > "$WORK/wrap-bare.txt" 2>/dev/null
wrap_hits=$(wc -l < "$WORK/wrap-bare.txt" | tr -d ' ')
if [ "$wrap_hits" = "0" ]; then
  pass "AC1: no git-wrapper init call without -b"
else
  fail "AC1: no git-wrapper init call without -b" "$wrap_hits line(s): $(LC_ALL=C head -3 "$WORK/wrap-bare.txt")"
fi

# --- AC5: the fix lives in the fixtures, not the runner ---------------------
# No workflow may gain a `git config` step: a clean runner keeps catching this
# defect class on other hosts.
WF_CFG=$(LC_ALL=C grep -rn 'git config' "$ROOT/.github/workflows" 2>/dev/null | wc -l | tr -d ' ')
assert_eq "AC5: no git config step in any workflow" "0" "$WF_CFG"

# AC5 companion: no committed script sets init.defaultBranch either — the
# branch is declared per `git init`, never by configuring a host. This suite is
# excluded by its one exact path: it names the key in its own control config (DRIVER-RULING-848-SHIP-1).
IDB=$(LC_ALL=C grep -rEn 'init\.defaultBranch' "$ROOT/skills" "$ROOT/tools" --include='*.sh' 2>/dev/null \
  | LC_ALL=C grep -vxF "$SELF_REL" | LC_ALL=C grep -v "^$ROOT/$SELF_REL:" | wc -l | tr -d ' ')
assert_eq "AC5: no .sh under skills/ or tools/ sets init.defaultBranch" "0" "$IDB"

# --- AC2: the gate is a discovered suite ------------------------------------
# tools/run-all-tests.sh discovers test.sh, test-*.sh and *-test.sh, so this
# file name must stay in that pattern for the gate to run on every lane.
case "$SELF_NAME" in
  test.sh|test-*.sh|*-test.sh) pass "AC2: $SELF_NAME matches the discovery pattern" ;;
  *) fail "AC2: $SELF_NAME matches the discovery pattern" "not test.sh/test-*.sh/*-test.sh" ;;
esac

# --- AC2 dynamic half: the cdtci environment --------------------------------
# A fresh runner user with no init.defaultBranch config gets a non-master
# initial branch. Pinning GIT_CONFIG_GLOBAL at a main-default config reproduces
# that environment, and it is what turned these two suites red on `cdtci`
# (PASS=121 FAIL=9 and PASS=104 FAIL=3 — SPEC-053 Failure 1).
MAINCFG="$WORK/init-default-main.gitconfig"
printf '[init]\n\tdefaultBranch = main\n' > "$MAINCFG"

for suite in skills/council/test-deferred-claims.sh skills/release/test-ship-steps.sh; do
  if [ ! -f "$ROOT/$suite" ]; then
    fail "AC2: $suite runs under init.defaultBranch=main" "suite not found"
    continue
  fi
  OUT_FILE="$WORK/$(basename "$suite").out"
  ( cd "$ROOT" && GIT_CONFIG_GLOBAL="$MAINCFG" bash "$suite" ) > "$OUT_FILE" 2>&1
  rc=$?
  if [ "$rc" -eq 0 ]; then
    pass "AC2: $suite passes under init.defaultBranch=main"
  else
    fail "AC2: $suite passes under init.defaultBranch=main" "rc=$rc"
    LC_ALL=C grep -E '^FAIL|src refspec|pathspec' "$OUT_FILE" | LC_ALL=C head -12
  fi
done

# The reproduction must be real: under the same config a bare init lands on
# main, so a green dynamic half above is not a no-op environment.
NEG_REPO="$WORK/neg-repo"
mkdir -p "$NEG_REPO"
( cd "$NEG_REPO" && GIT_CONFIG_GLOBAL="$MAINCFG" git init -q . >/dev/null 2>&1 )
branch=$( git -C "$NEG_REPO" symbolic-ref --short HEAD 2>/dev/null )
assert_eq "dynamic-half control: the main-default config is in effect (a bare init lands on main)" "main" "$branch"

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
