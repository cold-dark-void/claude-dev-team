#!/usr/bin/env bash
# SPEC-030 R17 (CDT-534 round 2): pool-era bites that tools/run-all-tests-test.sh
# (at its 1000-line cap) cannot hold — R37 `git rm` / `git mv` overlay, R39
# worker hygiene on a reused worker, and the AC14 shapes (macos-scope,
# --portable, PATH git shim) at --jobs 2. Same harness contract as the sibling
# bite test: RUNNER + TMP set before sourcing the shared R17 harness; owns
# PASS/FAIL/OUT/ERR/RC; never touches the real repo tree; all temp material
# under mktemp -d / $TMPDIR, removed on EXIT.
#
# The final case is the AC12 red-then-green receipt: the rm/mv/leak trees are
# re-run against the round-1 runner (git show 9a61f6b:tools/run-all-tests.sh
# extracted to a temp CLI -- it has --jobs, but neither the rm/mv overlay nor
# the full worker restore) and must FAIL there for the probes' recorded
# reasons, then PASS against this tree (the green runs above). Skipped with a
# NOTE when the round-1 object is not present.
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd "$HERE/.." && pwd)
RUNNER="$REPO_ROOT/tools/run-all-tests.sh"
# Round-1 runner (pre-pool-fix): has --jobs, but not the rm/mv overlay and
# not the full R39 restore -- the caseP7 reds must fail for exactly those.
RED_SHA=9a61f6b341dbd92095df8c69f010a720c60f7c2e

PASS=0
FAIL=0
OUT=""
ERR=""
RC=0

TMP=$(mktemp -d "${TMPDIR:-/tmp}/run-all-tests-pool-test.XXXXXX"); export TMPDIR="$TMP" # CDT-545: keep-dirs land in the cleaned $TMP, not the host's
trap 'rm -rf "$TMP"' EXIT

. "$REPO_ROOT/tests/lib/run-all-tests-harness.sh"

# Case P1 (CDT-534 R37/AC8): a planted staged `git rm` of a tracked file is
# absent from every worker — index and worktree. The probe self-asserts (exit
# 1 on violation), so a runner that drops the deletion FAILs the probe.
P1=$(new_root)
printf 'doomed\n' > "$P1/doomed.txt"
git -C "$P1" add doomed.txt
git -C "$P1" -c user.name=T -c user.email=t@t commit -qm base
git -C "$P1" rm -q doomed.txt
EVID1="$TMP/evid-rm.txt"
cat > "$P1/z-probe-test.sh" <<EOF
#!/usr/bin/env bash
rc=0
if [ -e doomed.txt ]; then printf 'WT_PRESENT\n' >> "$EVID1"; rc=1; fi
if git ls-files --error-unmatch doomed.txt >/dev/null 2>&1; then printf 'IX_PRESENT\n' >> "$EVID1"; rc=1; fi
exit \$rc
EOF
git -C "$P1" add z-probe-test.sh

run_runner --root "$P1" --jobs 2
expect_exit 0 "caseP1 staged git rm run passes at --jobs 2"
expect_out "PASS z-probe-test.sh" "caseP1 probe passes in the worker"
[ -s "$EVID1" ] && fail "caseP1 worker saw the removed file: $(cat "$EVID1")" || pass

# Case P2 (CDT-534 R37/AC8): a planted staged `git mv` shows the new path
# cached (with the moved bytes) and the old path gone, in the worker.
P2=$(new_root)
printf 'moved-bytes\n' > "$P2/old.txt"
git -C "$P2" add old.txt
git -C "$P2" -c user.name=T -c user.email=t@t commit -qm base
git -C "$P2" mv old.txt new.txt
EVID2="$TMP/evid-mv.txt"
cat > "$P2/z-probe-test.sh" <<EOF
#!/usr/bin/env bash
rc=0
if [ -e old.txt ]; then printf 'OLD_WT_PRESENT\n' >> "$EVID2"; rc=1; fi
if git ls-files --error-unmatch old.txt >/dev/null 2>&1; then printf 'OLD_IX_PRESENT\n' >> "$EVID2"; rc=1; fi
[ "\$(git show :new.txt 2>/dev/null)" = "moved-bytes" ] || { printf 'IX_NEW=%s\n' "\$(git show :new.txt 2>/dev/null)" >> "$EVID2"; rc=1; }
[ "\$(cat new.txt 2>/dev/null)" = "moved-bytes" ] || { printf 'WT_NEW=%s\n' "\$(cat new.txt 2>/dev/null)" >> "$EVID2"; rc=1; }
exit \$rc
EOF
git -C "$P2" add z-probe-test.sh

run_runner --root "$P2" --jobs 2
expect_exit 0 "caseP2 staged git mv run passes at --jobs 2"
expect_out "PASS z-probe-test.sh" "caseP2 probe passes in the worker"
[ -s "$EVID2" ] && fail "caseP2 worker lost the rename state: $(cat "$EVID2")" || pass

# Case P3 (CDT-534 R39/AC13): worker hygiene on a REUSED worker. a-leak is
# dispatched first and slow (holds worker 1 for ~2s): it writes an ignored
# .claude/ file, a stray ref and a dummy commit. b-hold is dispatched second
# and holds worker 2 for ~5s — longer than a-leak — so when a-leak leaks at
# ~2s, worker 1 is the only free slot: y-mid then z-probe recycle worker 1,
# and worker 2 stays pinned until b-hold returns. z-probe therefore observes
# the worker a-leak used: seed HEAD, no stray ref, no leftover ignored file,
# clean porcelain. (With an instant second dispatch the probe could land on
# worker 2 while worker 1 is still leaking, so a no-op restore_worker would
# pass — the hold pins the probe onto the leaked worker.) The probe
# self-asserts, so the round-1 runner's incomplete restore FAILs it (that
# red is case P7's receipt).
# Everything but the probe is committed at setup: a staged entry would be
# consumed by a-leak's dummy commit and look like dirt. The probe stays
# untracked (??) — present before and after a-leak, so R9 stays quiet and
# restore recopies it from the seed's others list.
P3=$(new_root)
printf '.claude/\n' > "$P3/.gitignore"
printf 'seed\n' > "$P3/seed.txt"
cat > "$P3/a-leak-test.sh" <<'EOF'
#!/usr/bin/env bash
mkdir -p .claude && printf 'leak\n' > .claude/leftover.txt
git update-ref refs/heads/leaked-branch HEAD
git -c user.name=T -c user.email=t@t commit -qm dummy --allow-empty
sleep 2
exit 0
EOF
printf '#!/usr/bin/env bash\nsleep 5\nexit 0\n' > "$P3/b-hold-test.sh"
ok_suite > "$P3/y-mid-test.sh"
printf '#!/usr/bin/env bash\nexit 0\n' > "$P3/z-probe-test.sh"
git -C "$P3" add .gitignore seed.txt a-leak-test.sh b-hold-test.sh y-mid-test.sh
git -C "$P3" -c user.name=T -c user.email=t@t commit -qm seed
SEED_SHA_P3=$(git -C "$P3" rev-parse HEAD)
EVID3="$TMP/evid-leak.txt"
cat > "$P3/z-probe-test.sh" <<EOF
#!/usr/bin/env bash
{
  echo "HEAD=\$(git rev-parse HEAD)"
  git show-ref --verify --quiet refs/heads/leaked-branch && echo REF_PRESENT || echo REF_ABSENT
  [ -e .claude/leftover.txt ] && echo LEAK_PRESENT || echo LEAK_ABSENT
  git status --porcelain --untracked-files=all
  git status --porcelain --untracked-files=all | grep -v '^?? z-probe-test.sh\$' | grep -q . && echo DIRTY || echo CLEAN
} > "$EVID3"
rc=0
[ "\$(git rev-parse HEAD)" = "$SEED_SHA_P3" ] || rc=1
git show-ref --verify --quiet refs/heads/leaked-branch && rc=1
[ -e .claude/leftover.txt ] && rc=1
git status --porcelain --untracked-files=all | grep -v '^?? z-probe-test.sh\$' | grep -q . && rc=1
exit \$rc
EOF

run_runner --root "$P3" --jobs 2
expect_exit 0 "caseP3 leak run passes at --jobs 2 (restore_worker held)"
expect_out "4 suites: 4 passed, 0 failed, 0 timed out, 0 quarantined, 0 skipped" "caseP3 all four suites counted"
expect_out "PASS z-probe-test.sh" "caseP3 probe saw seed state on the reused worker"
if grep -q "^HEAD=$SEED_SHA_P3\$" "$EVID3" && grep -q REF_ABSENT "$EVID3" \
   && grep -q LEAK_ABSENT "$EVID3" && grep -q CLEAN "$EVID3"; then pass; else
  fail "caseP3 reused worker evidence is not seed state: $(cat "$EVID3")"
fi

# Case P4 (CDT-534 AC14): a macos-scoped quarantine entry still turns a red
# suite QUARANTINED (exit 0, counted) at --jobs 2 --platform macos.
P4=$(new_root)
fail_suite > "$P4/a-red-test.sh"
git -C "$P4" add -A
mkdir -p "$P4/tools"
printf 'a-red-test.sh macos red at jobs 2\n' > "$P4/tools/test-quarantine.txt"
run_runner --root "$P4" --jobs 2 --platform macos
expect_exit 0 "caseP4 macos-scope quarantine does not fail --jobs 2"
expect_out "QUARANTINED a-red-test.sh (exit 1)" "caseP4 QUARANTINED line at --jobs 2"
expect_out "1 suites: 0 passed, 0 failed, 0 timed out, 1 quarantined, 0 skipped" "caseP4 quarantined suite counted in the summary"

# Case P5 (CDT-534 AC14/R38): --portable composes with --jobs 2 — the filter
# still applies, the pool engages, output stays in R4 order, and a portable
# failure still exits 1.
P5=$(new_root)
ok_suite > "$P5/a-ok-test.sh"
printf '%s\n' '#!/usr/bin/env bash' 'mapfile -t xs < /dev/null' 'exit 1' > "$P5/m-gnu-test.sh"
printf '%s\n' '#!/usr/bin/env bash' 'exit 1' > "$P5/z-pfail-test.sh"
git -C "$P5" add -A

run_runner_split --root "$P5" --portable --jobs 2
expect_exit 1 "caseP5 --portable --jobs 2 fails the portable red suite"
expect_out "PASS a-ok-test.sh" "caseP5 portable suite ran through the pool"
expect_out "FAIL z-pfail-test.sh (exit 1)" "caseP5 portable red suite reported"
expect_not_out "m-gnu-test.sh" "caseP5 non-portable suite still excluded"
if echo "$ERR" | grep -qF "warn: portable: skipped 1 non-portable suite"; then pass; else
  fail "caseP5 portable warn missing at --jobs 2"
fi
P5_ORDER=$(printf '%s\n' "$OUT" | grep -nE '^(PASS|FAIL) ' | head -2 | cut -d: -f2 | tr '\n' ' ')
if [ "$P5_ORDER" = "PASS a-ok-test.sh FAIL z-pfail-test.sh (exit 1) " ]; then pass; else
  fail "caseP5 R4 order violated at --portable --jobs 2: [$P5_ORDER]"
fi

# Case P6 (CDT-534 AC14): a PATH git shim that logs every `git -C <root>`
# invocation records NOTHING after the first suite starts (the runner never
# runs git against --root while a jobs>1 suite is in flight). a-shim-slow is
# dispatched first: it sleeps 1s (aging out the runner's pre-pool git calls),
# stamps its start into the shared log, then holds the slot. The shim forwards
# to the real git and logs only `-C $SHIM_ROOT` calls.
P6=$(new_root)
cat > "$P6/a-shim-slow-test.sh" <<'EOF'
#!/usr/bin/env bash
sleep 1
printf 'SUITE %s\n' "$(date +%s)" >> "$SHIM_LOG"
sleep 2
exit 0
EOF
ok_suite > "$P6/z-shim-probe-test.sh"
git -C "$P6" add -A

SHIM_BIN="$TMP/shim-bin"
mkdir -p "$SHIM_BIN"
SHIM_LOG="$TMP/shim.log"
: > "$SHIM_LOG"
SHIM_REAL_GIT=$(command -v git)
export SHIM_LOG SHIM_REAL_GIT
cat > "$SHIM_BIN/git" <<'SHIMEOF'
#!/usr/bin/env bash
if [ "${SHIM_LOG:-}" ] && [ "$1" = "-C" ] && [ "${2:-}" = "$SHIM_ROOT" ]; then
  printf 'GIT %s\n' "$(date +%s)" >> "$SHIM_LOG" || true
fi
exec "$SHIM_REAL_GIT" "$@"
SHIMEOF
chmod +x "$SHIM_BIN/git"

shim_red_after_suite() { # 0 when a GIT line follows the first SUITE line
  awk '$1 == "SUITE" { seen = 1 } $1 == "GIT" && seen { found = 1 } END { exit found ? 0 : 1 }' "$SHIM_LOG"
}

# Negative control first: a suite that itself calls `git -C <root>` MUST show
# up in the log — proves the shim intercepts and the marker works. Without it
# an empty log would also mean a broken shim.
P6B=$(new_root)
cat > "$P6B/a-shim-violator-test.sh" <<'EOF'
#!/usr/bin/env bash
sleep 1
printf 'SUITE %s\n' "$(date +%s)" >> "$SHIM_LOG"
git -C "$SHIM_ROOT" rev-parse --show-toplevel >/dev/null
exit 0
EOF
ok_suite > "$P6B/z-shim-probe-test.sh"
git -C "$P6B" add -A
SHIM_ROOT=$(git -C "$P6B" rev-parse --show-toplevel)
export SHIM_ROOT
PATH="$SHIM_BIN:$PATH" run_runner --root "$P6B" --jobs 2
expect_exit 0 "caseP6b control run passes"
if grep -q '^SUITE ' "$SHIM_LOG" && shim_red_after_suite; then pass; else
  fail "caseP6b control: the shim did not record a suite-time git -C root call"
fi

# The real bite: no GIT line may follow the first SUITE line.
P6_ROOT=$(git -C "$P6" rev-parse --show-toplevel)
: > "$SHIM_LOG"
SHIM_ROOT="$P6_ROOT"
export SHIM_ROOT
PATH="$SHIM_BIN:$PATH" run_runner --root "$P6" --jobs 2
expect_exit 0 "caseP6 pool run under the git shim passes"
if grep -q '^SUITE ' "$SHIM_LOG"; then pass; else
  fail "caseP6 suite start marker missing from the shim log"
fi
if shim_red_after_suite; then
  fail "caseP6 the runner ran git against --root while suites were in flight: $(grep '^GIT' "$SHIM_LOG" | head -3)"
else pass; fi

# Case P8 (CDT-534 AC14): a macos-scoped entry on a PASSING suite at
# --jobs 2 keeps the PASS and prints the stale-entry warn: on stderr only
# (the sibling's case 16, in the pool era).
P8=$(new_root)
ok_suite > "$P8/test.sh"
git -C "$P8" add -A
mkdir -p "$P8/tools"
printf 'test.sh macos stale macos entry\n' > "$P8/tools/test-quarantine.txt"
run_runner_split --root "$P8" --jobs 2 --platform macos
expect_exit 0 "caseP8 stale macos entry passes at --jobs 2"
expect_out "PASS test.sh" "caseP8 still reports PASS at --jobs 2"
if echo "$ERR" | grep -qF "warn:"; then pass; else
  fail "caseP8 warn: line did not appear on stderr"
fi
if echo "$OUT" | grep -qF "warn:"; then
  fail "caseP8 warn: leaked onto stdout"
else pass; fi

# Case P9 (CDT-534 R7/AC5): the KILL grace at --jobs 2. The suite leader and
# its grandchild both survive the deadline TERM (caught / exec-inherited
# ignore), so only the watchdog's later KILL can end them: the run must not
# return before the 2s deadline, the suite must still be heartbeating
# at/after it (alive through the TERM), and the grandchild must be gone once
# the run returns (the KILL ran). No hard upper bound on elapsed: under load
# reaping may stretch, so dead-by-expect_no_process is the ceiling assertion.
P9=$(new_root)
TOK9="rat_caseP9_$$_marker"
HEART9="$TMP/heart9.txt"
: > "$HEART9"
export HEART9
cat > "$P9/a-tenacity-test.sh" <<EOF
#!/usr/bin/env bash
trap : TERM
( trap '' TERM; exec -a '$TOK9' sleep 987 ) &
while :; do
  printf '%s\n' "\$(date +%s)" >> "\$HEART9"
  sleep 1
done
EOF
ok_suite > "$P9/b-fast-test.sh"
git -C "$P9" add -A
T0=$(date +%s)
RUN_ALL_TESTS_TIMEOUT=2 run_runner --root "$P9" --jobs 2
T1=$(date +%s)
expect_exit 1 "caseP9 TERM-trapping suite times out at --jobs 2"
expect_out "TIMEOUT a-tenacity-test.sh (timed out after 2s)" "caseP9 TIMEOUT line at --jobs 2"
expect_out "PASS b-fast-test.sh" "caseP9 the concurrent suite still reported"
if awk -v t0="$T0" '$1 >= t0 + 2 { ok = 1 } END { exit ok ? 0 : 1 }' "$HEART9"; then pass; else
  fail "caseP9 no heartbeat at/after the 2s deadline (the TERM ended the suite)"
fi
if [ "$T1" -ge "$((T0 + 2))" ]; then pass; else
  fail "caseP9 run returned before the 2s deadline (T0=$T0 T1=$T1)"
fi
expect_no_process "$TOK9" "caseP9 grandchild survived the KILL grace"

# Case P10 (CDT-534 unstaged-deletion restore): a path deleted on disk but
# still in --root's index must stay deleted on a REUSED worker (restore's
# checkout-index -a -f would otherwise put it back -- results would depend on
# worker assignment). Same pinning shape as case P3 (b-pin sleep 5 > a-hold
# sleep 2): y-mid and z-probe recycle worker 1 after a-hold, so z-probe
# observes a restored worker. The probe self-asserts: gone.txt absent from
# the worktree, still tracked in the index.
P10=$(new_root)
printf 'gone\n' > "$P10/gone.txt"
git -C "$P10" add gone.txt
git -C "$P10" -c user.name=T -c user.email=t@t commit -qm base
rm "$P10/gone.txt"
printf '#!/usr/bin/env bash\nsleep 2\nexit 0\n' > "$P10/a-hold-test.sh"
printf '#!/usr/bin/env bash\nsleep 5\nexit 0\n' > "$P10/b-pin-test.sh"
ok_suite > "$P10/y-mid-test.sh"
printf '#!/usr/bin/env bash\nexit 0\n' > "$P10/z-probe-test.sh"
git -C "$P10" add a-hold-test.sh b-pin-test.sh y-mid-test.sh
git -C "$P10" -c user.name=T -c user.email=t@t commit -qm seed
EVID10="$TMP/evid-restore.txt"
cat > "$P10/z-probe-test.sh" <<EOF
#!/usr/bin/env bash
{
  [ -e gone.txt ] && echo GONE_WT_PRESENT || echo GONE_WT_ABSENT
  git ls-files --error-unmatch gone.txt >/dev/null 2>&1 && echo GONE_IX_PRESENT || echo GONE_IX_ABSENT
} > "$EVID10"
[ -e gone.txt ] && exit 1
git ls-files --error-unmatch gone.txt >/dev/null 2>&1 || exit 1
exit 0
EOF
run_runner --root "$P10" --jobs 2
expect_exit 0 "caseP10 unstaged-deletion tree passes at --jobs 2"
expect_out "4 suites: 4 passed, 0 failed, 0 timed out, 0 quarantined, 0 skipped" "caseP10 all four suites counted"
expect_out "PASS z-probe-test.sh" "caseP10 probe saw the deletion on the reused worker"
if grep -q GONE_WT_ABSENT "$EVID10" && grep -q GONE_IX_PRESENT "$EVID10"; then pass; else
  fail "caseP10 reused worker lost the unstaged deletion: $(cat "$EVID10")"
fi

# Case P11 (CDT-554): a suite orphan pins cwd in the worker tree (an orphaned
# background child outlives the suite; nothing reaps it) and an unremovable
# obstacle (a mode 000 dir -- the deterministic stand-in for the child's own
# file churn) makes rm -rf actually fail. The EXIT trap must retry, then warn
# on stderr naming the scratch path, and the run's exit code must stay 0.
# Non-root only: as root the mode 000 would not block the removal.
P11=$(new_root)
printf 'locked/\nchild.pid\n' > "$P11/.gitignore"
git -C "$P11" add .gitignore
git -C "$P11" -c user.name=T -c user.email=t@t commit -qm seed
TOK11="rat_caseP11_$$_pin"
cat > "$P11/a-pin-test.sh" <<EOF
#!/usr/bin/env bash
mkdir locked && touch locked/f && chmod 000 locked
( exec -a '$TOK11' sleep 60 ) &
printf '%s\n' "\$!" > child.pid
exit 0
EOF
git -C "$P11" add a-pin-test.sh

run_runner_split --root "$P11" --jobs 2
expect_exit 0 "caseP11 pinned-cwd run keeps exit 0"
expect_out "PASS a-pin-test.sh" "caseP11 suite itself still passes"
if echo "$ERR" | grep -qF "warn: scratch directory not removed"; then pass; else
  fail "caseP11 stderr warning missing: $ERR"
fi
if echo "$OUT" | grep -qF "warn: scratch directory not removed"; then
  fail "caseP11 warn leaked onto stdout"
else pass; fi
# Match the scratch name only (CDT-555): macOS names the physical path
# (/private/var/...) in the warn line, so grepping the logical $P11 prefix
# misses it. '.git/run-all-tests.<6 chars>' matches both forms.
if echo "$ERR" | grep -qE '\.git/run-all-tests\.[A-Za-z0-9]{6}'; then pass; else
  fail "caseP11 warning does not name the scratch path: $ERR"
fi
if ls -d "$P11"/.git/run-all-tests.* >/dev/null 2>&1; then pass; else
  fail "caseP11 scratch was removed despite the warning saying it survived"
fi
# The orphan outlives the run by design (the runner never signals suite
# grandchildren); test hygiene kills it, then unlocks and removes the scratch.
pkill -f -- "$TOK11" 2>/dev/null
sleep 0.3
chmod -R u+rwx "$P11"/.git/run-all-tests.* 2>/dev/null
rm -rf "$P11"/.git/run-all-tests.*

# Case P12 (CDT-545): a red suite under the pool leaves its FULL out.$k in a
# persistent keep-dir under $TMP (outside the scratch, so it is still there
# after the runner's cleanup) and the runner names the kept path on stderr.
# The marker line is printed first of 30: the 20-line failure tail cannot
# contain it, so finding it in the kept file proves full-output retention.
# The passing suite must leave no entry.
P12=$(new_root)
cat > "$P12/z-red-test.sh" <<'EOF'
#!/usr/bin/env bash
echo 'ASSERT_FAIL: expected 42 got 99'
i=1
while [ "$i" -le 29 ]; do
  echo "filler line $i"
  i=$((i + 1))
done
exit 1
EOF
ok_suite > "$P12/a-ok-test.sh"
git -C "$P12" add -A
rm -rf "$TMP"/run-all-tests-failed.*

run_runner_split --root "$P12" --jobs 2
expect_exit 1 "caseP12 red pool run fails"
expect_out "FAIL z-red-test.sh (exit 1)" "caseP12 red suite reported"
P12_KEEP=$(ls -d "$TMP"/run-all-tests-failed.* 2>/dev/null | head -1)
if [ -n "$P12_KEEP" ] && [ "$(ls -d "$TMP"/run-all-tests-failed.* 2>/dev/null | wc -l)" -eq 1 ]; then pass; else
  fail "caseP12 exactly one keep-dir expected: [$P12_KEEP]"
fi
if [ -f "$P12_KEEP/z-red-test.sh.out" ]; then pass; else
  fail "caseP12 kept output missing for the failed suite: $P12_KEEP"
fi
if grep -qF 'ASSERT_FAIL: expected 42 got 99' "$P12_KEEP/z-red-test.sh.out"; then pass; else
  fail "caseP12 kept output lacks the first-line failing assertion (not the full output)"
fi
if [ ! -e "$P12_KEEP/a-ok-test.sh.out" ] && [ "$(ls "$P12_KEEP" | wc -l)" -eq 1 ]; then pass; else
  fail "caseP12 keep-dir holds an entry for a passing suite: $(ls "$P12_KEEP")"
fi
if echo "$ERR" | grep -qF "kept full output for z-red-test.sh: $P12_KEEP/z-red-test.sh.out"; then pass; else
  fail "caseP12 runner did not name the kept path on stderr: $ERR"
fi
if echo "$OUT" | grep -qF 'kept full output'; then
  fail "caseP12 kept-output notice leaked onto stdout (breaks R10 byte-identity)"
else pass; fi
rm -rf "$P12_KEEP"

# Case P13 (CDT-545): a fully green pool run creates no keep-dir at all.
P13=$(new_root)
ok_suite > "$P13/a-green-one-test.sh"
ok_suite > "$P13/b-green-two-test.sh"
git -C "$P13" add -A
run_runner --root "$P13" --jobs 2
expect_exit 0 "caseP13 green pool run passes"
if ls -d "$TMP"/run-all-tests-failed.* >/dev/null 2>&1; then
  fail "caseP13 green run created a keep-dir: $(ls -d "$TMP"/run-all-tests-failed.*)"
else pass; fi

# Case P14 (CDT-620 T1, AC A): the SERIAL path keeps a red suite's FULL output.
# CDT-545's keep-dir was pool-only, so the macos lane (--portable --platform
# macos, serial) printed only the 20-line tail and its diagnosability step
# found nothing. Same contract as caseP12: exactly one keep-dir under $TMP, the
# first failing line inside it (below the tail window), nothing for the passing
# suite, the kept path named on stderr, and no R10 stdout leak.
P14=$(new_root)
cat > "$P14/z-red-test.sh" <<'EOF'
#!/usr/bin/env bash
echo 'ASSERT_FAIL: expected 42 got 99'
i=1
while [ "$i" -le 29 ]; do
  echo "filler line $i"
  i=$((i + 1))
done
exit 1
EOF
ok_suite > "$P14/a-ok-test.sh"
git -C "$P14" add -A
rm -rf "$TMP"/run-all-tests-failed.*

run_runner_split --root "$P14" --jobs 1
expect_exit 1 "caseP14 serial red run fails"
expect_out "FAIL z-red-test.sh (exit 1)" "caseP14 serial red suite reported"
expect_out "PASS a-ok-test.sh" "caseP14 serial passing suite reported"
P14_KEEP=$(ls -d "$TMP"/run-all-tests-failed.* 2>/dev/null | head -1)
if [ -n "$P14_KEEP" ] && [ "$(ls -d "$TMP"/run-all-tests-failed.* 2>/dev/null | wc -l)" -eq 1 ]; then pass; else
  fail "caseP14 exactly one keep-dir expected on the serial path: [$P14_KEEP]"
fi
if [ -f "$P14_KEEP/z-red-test.sh.out" ]; then pass; else
  fail "caseP14 kept output missing for the serial red suite: $P14_KEEP"
fi
if grep -qF 'ASSERT_FAIL: expected 42 got 99' "$P14_KEEP/z-red-test.sh.out" 2>/dev/null; then pass; else
  fail "caseP14 kept output lacks the first-line failing assertion (not the full output)"
fi
if [ ! -e "$P14_KEEP/a-ok-test.sh.out" ] && [ "$(ls "$P14_KEEP" 2>/dev/null | wc -l)" -eq 1 ]; then pass; else
  fail "caseP14 keep-dir holds an entry for a passing suite: $(ls "$P14_KEEP" 2>/dev/null)"
fi
if echo "$ERR" | grep -qF "kept full output for z-red-test.sh: $P14_KEEP/z-red-test.sh.out"; then pass; else
  fail "caseP14 runner did not name the kept path on stderr: $ERR"
fi
if echo "$OUT" | grep -qF 'kept full output'; then
  fail "caseP14 kept-output notice leaked onto stdout (breaks R10 byte-identity)"
else pass; fi
rm -rf "$TMP"/run-all-tests-failed.*

# Case P15 (CDT-620 T1, AC A): a green serial run creates no keep-dir, a
# QUARANTINED serial suite is kept like a FAIL, and a SKIPped suite is not.
P15=$(new_root)
ok_suite > "$P15/a-green-one-test.sh"
ok_suite > "$P15/b-green-two-test.sh"
git -C "$P15" add -A
run_runner --root "$P15" --jobs 1
expect_exit 0 "caseP15 green serial run passes"
if ls -d "$TMP"/run-all-tests-failed.* >/dev/null 2>&1; then
  fail "caseP15 green serial run created a keep-dir: $(ls -d "$TMP"/run-all-tests-failed.*)"
else pass; fi

P15B=$(new_root)
fail_suite > "$P15B/a-red-test.sh"
skip_suite > "$P15B/b-skip-test.sh"
mkdir -p "$P15B/tools"
printf 'a-red-test.sh all red on the serial path\n' > "$P15B/tools/test-quarantine.txt"
git -C "$P15B" add -A
rm -rf "$TMP"/run-all-tests-failed.*
run_runner --root "$P15B" --jobs 1
expect_exit 0 "caseP15 quarantined serial red run exits 0"
expect_out "QUARANTINED a-red-test.sh" "caseP15 quarantined suite reported"
P15_KEEP=$(ls -d "$TMP"/run-all-tests-failed.* 2>/dev/null | head -1)
if [ -f "$P15_KEEP/a-red-test.sh.out" ]; then pass; else
  fail "caseP15 QUARANTINED suite's output was not kept: $P15_KEEP"
fi
if ls "$TMP"/run-all-tests-failed.*/b-skip-test.sh.out >/dev/null 2>&1; then
  fail "caseP15 keep-dir holds an entry for a SKIPped suite"
else pass; fi
rm -rf "$TMP"/run-all-tests-failed.*

# Case P16 (CDT-620 T6, AC E): a reused worker's tmp wipe must not destroy a
# scratch a previous suite's grandchild is still writing. The v2.1.9 CI flake:
# tools/run-all-tests-test.sh runs the runner nested, so the nested runner's
# WORKDIR sat in $TMPDIR (w.8.tmp); the outer dispatch_suite's `rm -rf` of the
# reused worker's tmp deleted it mid-run and the nested run lost quarantine.tsv
# / suite.out. a-bg plants a writer that lands 3s after its suite exits;
# c-check runs on the SAME worker (jobs=2, three suites) and must find the
# written file. RED against the in-place wipe, green against a per-dispatch
# HOME/TMPDIR that is never deleted inside the run.
P16=$(new_root)
EVID16="$TMP/p16-nested-dir.txt"
: > "$EVID16"
cat > "$P16/a-bg-test.sh" <<EOF
#!/usr/bin/env bash
nested="\${TMPDIR:-/tmp}/p16-nested.\$\$"
mkdir -p "\$nested" || exit 1
printf '%s\n' "\$nested" >> "$EVID16"
( sleep 3; printf 'late\n' > "\$nested/late.out" ) &
exit 0
EOF
ok_suite > "$P16/b-ok-test.sh"
cat > "$P16/c-check-test.sh" <<EOF
#!/usr/bin/env bash
nested=\$(head -n 1 "$EVID16")
[ -n "\$nested" ] || { echo 'P16_NO_EVIDENCE'; exit 1; }
i=0
while [ "\$i" -lt 30 ]; do
  [ -f "\$nested/late.out" ] && break
  sleep 0.2
  i=\$((i + 1))
done
if [ ! -f "\$nested/late.out" ]; then
  echo 'P16_NESTED_SCRATCH_WIPED'
  exit 1
fi
grep -q late "\$nested/late.out"
EOF
git -C "$P16" add -A

run_runner --root "$P16" --jobs 2
expect_exit 0 "caseP16 reused-worker scratch survives the next dispatch"
expect_out "PASS a-bg-test.sh" "caseP16 background-writer suite passes"
expect_out "PASS c-check-test.sh" "caseP16 nested scratch intact on the reused worker"

# Case P17 (CDT-894 R40): every --shard usage-error shape exits 64 BEFORE any
# suite runs. The probe suite appends a line whenever it executes, so an empty
# evidence file proves nothing ran. Shapes: missing value, empty value,
# non-integer halves, zero, negative, K > N, and the malformed forms (empty
# half, extra '/', no '/'). The usage line must reach stderr, and --list must
# not soften the pre-run 64.
P17=$(new_root)
EVID17="$TMP/p17-ran.txt"
: > "$EVID17"
cat > "$P17/a-probe-test.sh" <<EOF
#!/usr/bin/env bash
printf 'RAN\n' >> "$EVID17"
exit 0
EOF
git -C "$P17" add -A

for spec in '' '=' 'a/b' '1/x' 'x/2' '0/1' '1/0' '-1/2' '1/-2' '2/1' '1/' '/2' '1/2/3' '3' '1/2/'; do
  run_runner_split --root "$P17" --shard "$spec"
  if [ "$RC" -eq 64 ] && printf '%s\n' "$ERR" | grep -qF 'Usage:'; then pass; else
    fail "caseP17 --shard '$spec' -> exit $RC with stderr: $ERR"
  fi
  if printf '%s\n' "$OUT" | grep -qE '^(PASS|FAIL|SKIP|TIMEOUT) '; then
    fail "caseP17 --shard '$spec' ran a suite: $OUT"
  fi
done
run_runner_split --root "$P17" --shard   # flag with no value at all
expect_exit 64 "caseP17 --shard with no value exits 64"
if printf '%s\n' "$ERR" | grep -qF 'Usage:'; then pass; else
  fail "caseP17 bare --shard printed no usage line: $ERR"
fi
run_runner_split --root "$P17" --list --shard 2/1
expect_exit 64 "caseP17 --list --shard 2/1 exits 64 (pre-run validation)"
if [ -s "$EVID17" ]; then
  fail "caseP17 a suite executed for a bad --shard spec ($(wc -l < "$EVID17") lines)"
else pass; fi

# Case P18 (CDT-894 AC2/R40): the shards over 1..N partition the discovery list.
# Seven suites, N=3, at --jobs 2: each shard runs a subset, the three are
# pairwise disjoint, their union is exactly --list, every suite executes
# exactly once, the assignment repeats across runs, and the serial path
# (jobs=1) picks the same slices as the pool.
P18=$(new_root)
EVID18="$TMP/p18-ran.txt"
: > "$EVID18"
for s in a b c d e f g; do
  cat > "$P18/$s-suite-test.sh" <<EOF
#!/usr/bin/env bash
printf '%s\n' '$s' >> "$EVID18"
exit 0
EOF
done
git -C "$P18" add -A
LIST18=$(bash "$RUNNER" --root "$P18" --list)

for k in 1 2 3; do
  run_runner_split --root "$P18" --jobs 2 --shard "$k/3"
  expect_exit 0 "caseP18 shard $k/3 pool run passes"
  printf '%s\n' "$OUT" | grep -E '^PASS ' | awk '{print $2}' > "$TMP/p18.pool.$k"
  printf '%s\n' "$OUT" | grep -E '^PASS ' > "$TMP/p18.poolraw.$k"
  printf '%s\n' "$OUT" > "$TMP/p18.poolfull.$k"
  if LC_ALL=C sort -c "$TMP/p18.pool.$k" 2>/dev/null; then pass; else
    fail "caseP18 shard $k/3 output is not in sorted order: $(tr '\n' ' ' < "$TMP/p18.pool.$k")"
  fi
done
if [ "$(cat "$TMP"/p18.pool.1 "$TMP"/p18.pool.2 "$TMP"/p18.pool.3 | LC_ALL=C sort)" \
     = "$(printf '%s\n' "$LIST18" | LC_ALL=C sort)" ]; then pass; else
  fail "caseP18 union of shards 1..3 != --list: [$(cat "$TMP"/p18.pool.* | tr '\n' ' ')]"
fi
if [ -z "$(cat "$TMP"/p18.pool.1 "$TMP"/p18.pool.2 "$TMP"/p18.pool.3 | LC_ALL=C sort | uniq -d)" ]; then
  pass
else
  fail "caseP18 shards are not pairwise disjoint: $(cat "$TMP"/p18.pool.* | LC_ALL=C sort | uniq -d | tr '\n' ' ')"
fi
if [ "$(wc -l < "$EVID18")" -eq 7 ] \
   && [ -z "$(LC_ALL=C sort "$EVID18" | uniq -c | awk '$1 != 1')" ]; then pass; else
  fail "caseP18 a suite ran more/less than once: $(LC_ALL=C sort "$EVID18" | uniq -c | tr '\n' ';')"
fi
# Determinism: shard 2/3 replayed must print the identical result lines.
run_runner_split --root "$P18" --jobs 2 --shard 2/3
if [ "$OUT" = "$(cat "$TMP/p18.poolfull.2")" ]; then pass; else
  fail "caseP18 shard 2/3 assignment is not deterministic across runs"
fi
# The serial path slices the same way (jobs=1 identity path).
for k in 1 2 3; do
  run_runner --root "$P18" --jobs 1 --shard "$k/3"
  printf '%s\n' "$OUT" | grep -E '^PASS ' | awk '{print $2}' > "$TMP/p18.serial.$k"
  if cmp -s "$TMP/p18.serial.$k" "$TMP/p18.pool.$k"; then pass; else
    fail "caseP18 serial shard $k/3 != pool shard $k/3: [$(tr '\n' ' ' < "$TMP/p18.serial.$k")]"
  fi
done

# Case P19 (CDT-894 AC2/R40): --shard 1/1 runs the whole list, and --list keeps
# printing the FULL discovery list even with a shard selector.
run_runner --root "$P18" --jobs 2 --shard 1/1
expect_exit 0 "caseP19 --shard 1/1 passes"
expect_out "7 suites: 7 passed, 0 failed, 0 timed out, 0 quarantined, 0 skipped" \
  "caseP19 --shard 1/1 runs every suite"
LIST19=$(bash "$RUNNER" --root "$P18" --list --shard 1/3)
if [ "$LIST19" = "$LIST18" ]; then pass; else
  fail "caseP19 --list --shard 1/3 printed a sliced list: $(printf '%s' "$LIST19" | tr '\n' ' ')"
fi

# Case P20 (CDT-894 AC2/R40): --shard composes with --portable, --platform
# (quarantine scope), the R9 dirty check, and the CDT-545 keep-dir.
# (a) --portable filters BEFORE the slice: the non-portable suite leaves the
# list, so the shards partition the portable list only.
P20=$(new_root)
ok_suite > "$P20/a-ok-test.sh"
printf '%s\n' '#!/usr/bin/env bash' 'mapfile -t xs < /dev/null' 'exit 1' > "$P20/m-gnu-test.sh"
ok_suite > "$P20/z-ok-test.sh"
git -C "$P20" add -A
run_runner --root "$P20" --portable --jobs 2 --shard 1/1
expect_exit 0 "caseP20a --portable --shard 1/1 passes"
expect_not_out "m-gnu-test.sh" "caseP20a portable filter still applies under --shard"
expect_out "PASS z-ok-test.sh" "caseP20a shard 1/1 runs the portable tail suite"

# (b) quarantine scope + a red suite inside a shard: QUARANTINED, exit 0, and
# the red suite's full output still lands in the keep-dir.
P20B=$(new_root)
fail_suite > "$P20B/a-red-test.sh"
ok_suite > "$P20B/z-ok-test.sh"
mkdir -p "$P20B/tools"
printf 'a-red-test.sh macos red in shard 1\n' > "$P20B/tools/test-quarantine.txt"
git -C "$P20B" add -A
rm -rf "$TMP"/run-all-tests-failed.*
run_runner_split --root "$P20B" --jobs 2 --platform macos --shard 1/2
expect_exit 0 "caseP20b quarantined red suite in shard 1/2 exits 0"
expect_out "QUARANTINED a-red-test.sh (exit 1)" "caseP20b macos-scoped entry applies inside the shard"
P20_KEEP=$(ls -d "$TMP"/run-all-tests-failed.* 2>/dev/null | head -1)
if [ -f "$P20_KEEP/a-red-test.sh.out" ]; then pass; else
  fail "caseP20b keep-dir did not hold the shard's quarantined output: $P20_KEEP"
fi
rm -rf "$TMP"/run-all-tests-failed.*

# (c) R9 dirty check inside a shard: shard 1/1 runs the dirtier and fails.
P20C=$(new_root)
dirty_suite > "$P20C/a-dirty-test.sh"
git -C "$P20C" add -A
run_runner --root "$P20C" --jobs 2 --shard 1/1
expect_exit 1 "caseP20c dirty suite in a shard fails"
expect_out "FAIL a-dirty-test.sh (modified the working tree)" \
  "caseP20c R9 dirty check fires inside a shard"

# Case P21 (CDT-894 AC2): with no selector the runner is byte-identical to the
# pre-CDT-894 runner. Both run the same mixed tree (pass + fail + skip +
# quarantine) serially and in the pool; stdout+stderr must match after the
# keep-dir, setpgid, and CDT-843 slowest notices are stripped from both sides.
# The pre-change runner is pinned to the tagged release v2.10.25 — the last
# tagged tip before CDT-894, an ancestor every land shape keeps (a
# squash-land/release fold drops the feature-branch spec commit, and a missing
# object would silently SKIP this case). Its tools/run-all-tests.sh is identical
# to the spec-commit tree (`git diff 80e6f202 a16170f7 -- tools/run-all-tests.sh
# tools/run-all-tests-pool.sh` is empty), and it is extracted next to this
# tree's worker-pool helper, which CDT-894 does not touch — the runner locates
# that helper beside $0.
PRE_SHA=80e6f20218f563ac3969014b18cb8d113301d819
PRE_DIR="$TMP/pre-894-tools"
mkdir -p "$PRE_DIR"
if git -C "$REPO_ROOT" cat-file -e "$PRE_SHA:tools/run-all-tests.sh" 2>/dev/null \
   && git -C "$REPO_ROOT" show "$PRE_SHA:tools/run-all-tests.sh" > "$PRE_DIR/run-all-tests.sh" 2>/dev/null \
   && cp "$REPO_ROOT/tools/run-all-tests-pool.sh" "$PRE_DIR/run-all-tests-pool.sh"; then
  P21=$(new_root)
  ok_suite > "$P21/a-ok-test.sh"
  fail_suite > "$P21/b-red-test.sh"
  skip_suite > "$P21/c-skip-test.sh"
  mkdir -p "$P21/tools"
  printf 'b-red-test.sh all red for the byte-identity compare\n' > "$P21/tools/test-quarantine.txt"
  git -C "$P21" add -A
  P21_FILTER_INPUT=$(printf '%s\n' \
    'before setpgid' \
    'child setpgid (123 to 456): Operation not permitted' \
    'runner: child setpgid (7 to 8): Operation not permitted' \
    'kept full output for b-red-test.sh: /tmp/keep/b-red-test.sh.out' \
    'child setpgid (123 to x): Operation not permitted' \
    'child setpgid (123 to 456): Operation permitted' \
    'slowest: 0s a-ok-test.sh' 'after setpgid')
  P21_FILTER_WANT=$(printf '%s\n' \
    'before setpgid' \
    'child setpgid (123 to x): Operation not permitted' \
    'child setpgid (123 to 456): Operation permitted' \
    'after setpgid')
  if [ "$(strip_keep_notice "$P21_FILTER_INPUT")" = "$P21_FILTER_WANT" ]; then
    pass "caseP21 strip helper drops setpgid, keep-dir, and slowest notices"
  else
    fail "caseP21 strip helper changed unexpected output: $(strip_keep_notice "$P21_FILTER_INPUT")"
  fi
  for j in 1 2; do
    run_runner --root "$P21" --jobs "$j"
    NEW_OUT="$OUT"; NEW_RC=$RC
    SAVED_RUNNER="$RUNNER"; RUNNER="$PRE_DIR/run-all-tests.sh"
    run_runner --root "$P21" --jobs "$j"
    RUNNER="$SAVED_RUNNER"
    OLD_OUT="$OUT"; OLD_RC=$RC
    if [ "$NEW_RC" -eq "$OLD_RC" ] \
       && [ "$(strip_keep_notice "$NEW_OUT")" = "$(strip_keep_notice "$OLD_OUT")" ]; then
      pass
    else
      fail "caseP21 no-selector output differs from the pre-CDT-894 runner at --jobs $j (rc $NEW_RC vs $OLD_RC): $(strip_keep_notice "$NEW_OUT" | comm -3 - <(strip_keep_notice "$OLD_OUT") | tr '\n' ';')"
    fi
  done
else
  pass
  echo "NOTE: $PRE_SHA:tools/run-all-tests.sh not present; caseP21 byte-identity skipped"
fi

# Case P7 (CDT-534 AC12): red-then-green receipt. The rm/mv/leak/restore
# trees are re-run against the round-1 runner (9a61f6b -- has --jobs, but
# neither the rm/mv overlay nor the full R39 restore) and must FAIL there
# for the probes' recorded reasons (the leak tree serially -- see below);
# green is the same trees above against this tree's runner. Skipped with a
# NOTE when the round-1 object is not available (shallow clone); the
# printed lines are the receipt.
RED_RUNNER="$TMP/red-run-all-tests.sh"
if git -C "$REPO_ROOT" cat-file -e "$RED_SHA:tools/run-all-tests.sh" 2>/dev/null \
   && git -C "$REPO_ROOT" show "$RED_SHA:tools/run-all-tests.sh" > "$RED_RUNNER" 2>/dev/null; then
  SAVED_RUNNER="$RUNNER"
  RUNNER="$RED_RUNNER"

  : > "$EVID1"
  run_runner --root "$P1" --jobs 2
  expect_exit 1 "caseP7 red: round-1 runner fails the staged-rm tree at --jobs 2"
  expect_out "FAIL z-probe-test.sh" "caseP7 red receipt: the rm probe fails (deletion not applied)"
  if grep -qE 'WT_PRESENT|IX_PRESENT' "$EVID1"; then pass; else
    fail "caseP1 red evidence missing WT_PRESENT/IX_PRESENT: $(cat "$EVID1")"
  fi
  echo "red-artifact: $RED_SHA --jobs 2 rm tree -> exit $RC: $(grep -hE 'WT_PRESENT|IX_PRESENT' "$EVID1" | sort -u | head -2 | tr '\n' ';')"

  : > "$EVID2"
  run_runner --root "$P2" --jobs 2
  expect_exit 1 "caseP7 red: round-1 runner fails the staged-mv tree at --jobs 2"
  expect_out "FAIL z-probe-test.sh" "caseP7 red receipt: the mv probe fails (rename state lost)"
  if grep -qE 'OLD_WT_PRESENT|OLD_IX_PRESENT|IX_NEW=' "$EVID2"; then pass; else
    fail "caseP2 red evidence missing rename-loss markers: $(cat "$EVID2")"
  fi
  echo "red-artifact: $RED_SHA --jobs 2 mv tree -> exit $RC: $(grep -hE 'OLD_WT_PRESENT|OLD_IX_PRESENT|IX_NEW=' "$EVID2" | sort -u | head -2 | tr '\n' ';')"

  : > "$EVID3"
  # Serial, not --jobs 2: the round-1 reap loop blocks in runlist order, so
  # at --jobs 2 the probe lands on the fresh worker 2 and misses the leak.
  # Serially the round-1 runner has no restore at all: the probe observes
  # a-leak's ignored file and stray ref in --root itself.
  run_runner --root "$P3"
  expect_exit 1 "caseP7 red: round-1 runner fails the leak tree serially"
  expect_out "FAIL z-probe-test.sh" "caseP7 red receipt: the leak probe fails without any restore"
  if grep -qE 'LEAK_PRESENT|REF_PRESENT|DIRTY' "$EVID3"; then pass; else
    fail "caseP3 red evidence missing leak markers: $(cat "$EVID3")"
  fi
  echo "red-artifact: $RED_SHA serial leak tree -> exit $RC: $(grep -hE 'LEAK_PRESENT|REF_PRESENT|DIRTY' "$EVID3" | sort -u | head -2 | tr '\n' ';')"

  : > "$EVID10"
  run_runner --root "$P10" --jobs 2
  expect_exit 1 "caseP7 red: round-1 runner fails the restore tree at --jobs 2"
  expect_out "FAIL z-probe-test.sh" "caseP7 red receipt: the restore probe fails (deletion put back)"
  if grep -q GONE_WT_PRESENT "$EVID10"; then pass; else
    fail "caseP10 red evidence missing GONE_WT_PRESENT: $(cat "$EVID10")"
  fi
  echo "red-artifact: $RED_SHA --jobs 2 restore tree -> exit $RC: $(grep -h GONE_WT_PRESENT "$EVID10" | head -1)"

  RUNNER="$SAVED_RUNNER"
else
  pass
  echo "NOTE: the round-1 runner ($RED_SHA:tools/run-all-tests.sh) not present; caseP7 red-then-green skipped"
fi
# Case P22 (CDT-843 AC2): stderr report cap/stream, top-3 membership, and
# non-increasing durations with path-ascending ties on serial and pool paths.
P22=$(new_root)
printf '#!/usr/bin/env bash\nsleep 1\nexit 0\n' > "$P22/a-fast-test.sh" || exit 1
printf '#!/usr/bin/env bash\nsleep 2\nexit 0\n' > "$P22/b-mid-test.sh" || exit 1
printf '#!/usr/bin/env bash\nsleep 3\nexit 0\n' > "$P22/c-slow-test.sh" || exit 1
for s in d e f g h i j k l; do ok_suite > "$P22/$s-zero-test.sh" || exit 1; done
git -C "$P22" add -A
for j in 1 2; do
  run_runner_split --root "$P22" --jobs "$j"
  expect_exit 0 "caseP22 report run at --jobs $j"
  SLOW22=$(printf '%s\n' "$ERR" | grep '^slowest: ' || :)
  if [ "$(printf '%s\n' "$SLOW22" | grep -c '^slowest: ')" -eq 10 ]; then pass; else
    fail "caseP22 --jobs $j did not cap the report at 10: $SLOW22"
  fi
  if [ "$(printf '%s\n' "$SLOW22" | awk '{print $3}' | head -3 | LC_ALL=C sort | tr '\n' ' ')" = 'a-fast-test.sh b-mid-test.sh c-slow-test.sh ' ]; then pass; else
    fail "caseP22 --jobs $j top-3 set mismatch: $SLOW22"
  fi
  if printf '%s\n' "$SLOW22" | awk '
    { s=$2; sub(/s$/, "", s); p=$3
      if (NR > 1 && (s > prev || (s == prev && p < prevp))) exit 1
      prev=s; prevp=p }
  '; then pass; else
    fail "caseP22 --jobs $j ordering/tie rule violated: $SLOW22"
  fi
  if printf '%s\n' "$OUT" | grep -q '^slowest: '; then
    fail "caseP22 --jobs $j slowest line leaked onto stdout"
  else pass; fi
done
# Case P23 (CDT-843 AC2): a fixed clock makes every suite tie, proving path
# order and the 10-of-12 cap deterministically.
P23=$(new_root)
for s in a b c d e f g h i j k l; do ok_suite > "$P23/$s-tie-test.sh" || exit 1; done
git -C "$P23" add -A
REAL_DATE=$(command -v date)
SHIM23="$TMP/date-shim-23"
mkdir -p "$SHIM23" || exit 1
cat > "$SHIM23/date" <<EOF || exit 1
#!/usr/bin/env bash
if [ "\${1:-}" = "+%s" ]; then
  printf '1000000000\n'
else
  exec "$REAL_DATE" "\$@"
fi
EOF
chmod +x "$SHIM23/date" || exit 1
PATH="$SHIM23:$PATH" run_runner_split --root "$P23" --jobs 2
expect_exit 0 "caseP23 tied-suite run passes"
SLOW23=$(printf '%s\n' "$ERR" | grep '^slowest: ' || :)
EXPECTED23=$(printf '%s\n' a-tie-test.sh b-tie-test.sh c-tie-test.sh d-tie-test.sh e-tie-test.sh f-tie-test.sh g-tie-test.sh h-tie-test.sh i-tie-test.sh j-tie-test.sh)
ACTUAL23=$(printf '%s\n' "$SLOW23" | awk '{print $3}')
if [ "$ACTUAL23" = "$EXPECTED23" ]; then pass; else
  fail "caseP23 tie order/cap mismatch: $SLOW23"
fi
# Case P24 (CDT-843 AC2): no report on an empty run; serial and pool timeout
# durations use the same completion point rather than the pool reap grace.
P24=$(new_root)
for j in 1 2; do
  run_runner_split --root "$P24" --jobs "$j"
  expect_exit 0 "caseP24 empty run at --jobs $j"
  [ -z "$ERR" ] && pass || fail "caseP24 empty run wrote stderr at --jobs $j: $ERR"
done
printf '#!/usr/bin/env bash\nsleep 5\nexit 0\n' > "$P24/a-timeout-test.sh" || exit 1
git -C "$P24" add -A
TIMEOUT_SECS=1; D24_SERIAL=0; for j in 1 2; do
  RUN_ALL_TESTS_TIMEOUT="$TIMEOUT_SECS" run_runner_split --root "$P24" --jobs "$j"; expect_exit 1 "caseP24 timeout run at --jobs $j"
  D24=$(printf '%s\n' "$ERR" | awk '$3 == "a-timeout-test.sh" { sub(/s$/, "", $2); print $2 }')
  case "$D24" in "$TIMEOUT_SECS"|"$((TIMEOUT_SECS + 1))") ;; *) fail "caseP24 timeout duration outside $TIMEOUT_SECS..$((TIMEOUT_SECS + 1)) at --jobs $j: $D24"; continue ;; esac
  if [ "$j" -eq 1 ]; then D24_SERIAL=$D24; else
    D24_DELTA=$((D24 - D24_SERIAL)); [ "$D24_DELTA" -ge 0 ] || D24_DELTA=$((-D24_DELTA))
    [ "$D24_DELTA" -le 1 ] && pass || fail "caseP24 timeout parity: serial=$D24_SERIAL pool=$D24"
  fi
done
echo "---"
echo "run-all-tests pool bite-test: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
