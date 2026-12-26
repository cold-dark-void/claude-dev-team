#!/usr/bin/env bash
# SPEC-010 ship-start.sh + push-release.sh fixtures. Isolated temp repos and
# local bare remotes only — no network. Run: bash skills/release/test-ship-steps.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
. "$REPO_ROOT/tests/lib/hermetic.sh"
hermetic_init

SHIP_START="$HERE/ship-start.sh"
PUSH_RELEASE="$HERE/push-release.sh"
LEAD_SUMMARY="$HERE/lead-summary.sh"
CHECK_VERSIONS="$HERE/check-version-surfaces.sh"

PASS=0
FAIL=0
OUT=""
RC=0

pass() { PASS=$((PASS + 1)); echo "PASS: $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $*"; }

expect_rc() {
  if [ "$RC" -eq "$1" ]; then
    pass "$2 → $1"
  else
    fail "$2 exit $RC != $1: $OUT"
  fi
}

expect_contains() {
  if grep -Fq -- "$1" <<<"$OUT"; then
    pass "output contains: $1"
  else
    fail "output missing: $1"
    echo "  out: $OUT" | head -c 400
    echo
  fi
}

expect_not_contains() {
  if grep -Fq -- "$1" <<<"$OUT"; then
    fail "output unexpectedly contains: $1"
  else
    pass "output does not contain: $1"
  fi
}

expect_remote_nff_policy() { # expect_remote_nff_policy REMOTE LABEL
  local actual
  actual=$(git -C "$1" config --get receive.denyNonFastForwards 2>/dev/null)
  if [ "$actual" = "true" ]; then
    pass "$2"
  else
    fail "$2: got '$actual'"
  fi
}

field() {
  # field NAME <<<"$OUT" -> value after NAME=
  printf '%s\n' "$OUT" | sed -n "s/^$1=//p"
}

make_repo() {
  local d
  d=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-XXXXXX")
  git -C "$d" init -q -b master
  git -C "$d" config user.email "test@example.com"
  git -C "$d" config user.name "Test"
  printf 'x\n' >"$d/f.txt"
  write_changelog_section "$d" "0.0.1" "baseline" "fixture"
  git -C "$d" add f.txt CHANGELOG.md
  git -C "$d" commit -q -m "fix: v0.0.1 — baseline"
  printf '%s\n' "$d"
}

# =========================== ship-start.sh ==================================

# --help → 0, usage on stdout
RC=0
OUT=$(bash "$SHIP_START" --help 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start --help"
expect_contains "Usage: ship-start.sh"

# unknown flag → 64
RC=0
OUT=$(bash "$SHIP_START" --nope 2>&1) && RC=0 || RC=$?
expect_rc 64 "ship-start unknown flag"

# not a git repo
NOT_GIT=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-nogit-XXXXXX")
RC=0
OUT=$(cd "$NOT_GIT" && bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
expect_rc 64 "ship-start not-a-repo"
rm -rf "$NOT_GIT"

# tagless repo: exit 0, LAST_TAG empty, snapshot exists and is empty
REPO=$(make_repo)
RC=0
OUT=$(cd "$REPO" && bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start tagless"
LAST_TAG=$(field LAST_TAG)
[ -z "$LAST_TAG" ] && pass "tagless LAST_TAG empty" || fail "tagless LAST_TAG not empty: $LAST_TAG"
SNAP=$(field TAG_SNAPSHOT)
if [ -f "$SNAP" ] && [ ! -s "$SNAP" ]; then
  pass "tagless snapshot exists and is empty"
else
  fail "tagless snapshot missing/nonempty: $SNAP"
fi
BEFORE_STATUS=$(git -C "$REPO" status --porcelain)
[ -z "$BEFORE_STATUS" ] && pass "ship-start leaves worktree clean" || fail "ship-start dirtied worktree: $BEFORE_STATUS"

GITDIR=$(git -C "$REPO" rev-parse --absolute-git-dir)
case "$SNAP" in
  "$GITDIR"/dev-team-release/tags-*.tsv) pass "snapshot path under git dir" ;;
  *) fail "snapshot path not under git dir: $SNAP" ;;
esac

# After a lightweight and an annotated tag: LAST_TAG=v0.1.0, snapshot lines
git -C "$REPO" tag v0.1.0
git -C "$REPO" tag -a v0.2.0 -m "annotated" 2>/dev/null
ANN_COMMIT=$(git -C "$REPO" rev-parse v0.2.0^{commit})
RC=0
OUT=$(cd "$REPO" && bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start with tags"
LAST_TAG=$(field LAST_TAG)
[ "$LAST_TAG" = "v0.2.0" ] || [ "$LAST_TAG" = "v0.1.0" ] && pass "LAST_TAG set: $LAST_TAG" || fail "LAST_TAG unexpected: $LAST_TAG"
SNAP=$(field TAG_SNAPSHOT)
if grep -qxF "$(printf 'refs/tags/v0.1.0\t%s' "$(git -C "$REPO" rev-parse v0.1.0^{commit})")" "$SNAP"; then
  pass "lightweight tag line correct"
else
  fail "lightweight tag line missing: $(cat "$SNAP")"
fi
if grep -qxF "$(printf 'refs/tags/v0.2.0\t%s' "$ANN_COMMIT")" "$SNAP"; then
  pass "annotated tag peeled line correct"
else
  fail "annotated tag peeled line missing: $(cat "$SNAP")"
fi

# Ambient SHIP_START_SHA (abbrev) → SHIP_START is the full SHA
ABBREV=$(git -C "$REPO" rev-parse --short HEAD)
FULL=$(git -C "$REPO" rev-parse HEAD)
RC=0
OUT=$(cd "$REPO" && SHIP_START_SHA="$ABBREV" bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start ambient sha"
SS=$(field SHIP_START)
[ "$SS" = "$FULL" ] && pass "ambient SHA resolves to full SHA" || fail "ambient SHA mismatch: $SS != $FULL"

# bad ambient SHA → 64
RC=0
OUT=$(cd "$REPO" && SHIP_START_SHA="deadbeef" bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
expect_rc 64 "ship-start bad ambient sha"
expect_contains "unresolvable ambient SHIP_START_SHA"

# --path SHA equals TAG_SNAPSHOT for that SHA
RC=0
OUT=$(cd "$REPO" && bash "$SHIP_START" --path "$FULL" 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start --path"
PATH_OUT="$OUT"
[ "$PATH_OUT" = "$GITDIR/dev-team-release/tags-$FULL.tsv" ] && pass "--path matches snapshot naming" || fail "--path mismatch: $PATH_OUT"

# --path with unresolvable SHA → 64
RC=0
OUT=$(cd "$REPO" && bash "$SHIP_START" --path nosuchsha 2>&1) && RC=0 || RC=$?
expect_rc 64 "ship-start --path bad sha"

# second run with a different HEAD sweeps the first file
printf 'y\n' >>"$REPO/f.txt"
git -C "$REPO" commit -qam "fix: v0.0.2 — second"
FIRST_FILE="$GITDIR/dev-team-release/tags-$FULL.tsv"
[ -f "$FIRST_FILE" ] && pass "first snapshot exists before sweep" || fail "first snapshot missing before sweep"
RC=0
OUT=$(cd "$REPO" && bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start second run"
if [ -f "$FIRST_FILE" ]; then
  fail "stale snapshot not swept: $FIRST_FILE"
else
  pass "stale snapshot swept"
fi
COUNT=$(find "$GITDIR/dev-team-release" -maxdepth 1 -name 'tags-*.tsv' | wc -l)
[ "$COUNT" -eq 1 ] && pass "exactly one snapshot after sweep" || fail "snapshot count after sweep: $COUNT"

# --clear removes every snapshot; dir removed when empty
RC=0
OUT=$(cd "$REPO" && bash "$SHIP_START" --clear 2>&1) && RC=0 || RC=$?
expect_rc 0 "ship-start --clear"
if [ -d "$GITDIR/dev-team-release" ] && [ -n "$(ls -A "$GITDIR/dev-team-release" 2>/dev/null)" ]; then
  fail "--clear left snapshots"
else
  pass "--clear left no snapshots"
fi

# linked worktree: path is under the worktree's own git dir
WT=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-wt-XXXXXX")
rmdir "$WT"
git -C "$REPO" worktree add -q -b wt-branch "$WT" HEAD >/dev/null 2>&1
if [ -d "$WT" ]; then
  WT_GITDIR=$(git -C "$WT" rev-parse --absolute-git-dir)
  RC=0
  OUT=$(cd "$WT" && bash "$SHIP_START" 2>&1) && RC=0 || RC=$?
  expect_rc 0 "ship-start in linked worktree"
  SNAP=$(field TAG_SNAPSHOT)
  case "$SNAP" in
    "$WT_GITDIR"/dev-team-release/*) pass "linked worktree snapshot under its own git dir" ;;
    *) fail "linked worktree snapshot path wrong: $SNAP (gitdir=$WT_GITDIR)" ;;
  esac
  git -C "$REPO" worktree remove -f "$WT" >/dev/null 2>&1
else
  fail "linked worktree not created"
fi

rm -rf "$REPO"

# =========================== push-release.sh =================================

setup_push_repo() {
  local d rd
  d=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-push-XXXXXX")
  git -C "$d" init -q -b master
  git -C "$d" config user.email "test@example.com"
  git -C "$d" config user.name "Test"
  printf 'x\n' >"$d/f.txt"
  write_changelog_section "$d" "0.1.0" "baseline" "fixture"
  git -C "$d" add f.txt CHANGELOG.md
  git -C "$d" commit -q -m "fix: v0.1.0 — baseline"
  git -C "$d" tag v0.1.0
  rd=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-remote-XXXXXX")
  git init -b master -q --bare "$rd"
  git -C "$rd" config receive.denyNonFastForwards true
  git -C "$d" remote add origin "$rd"
  printf 'y\n' >>"$d/f.txt"
  git -C "$d" commit -qam "fix: junk parent"
  git -C "$d" tag junk
  git -C "$d" tag v0.0.9
  git -C "$d" reset -q --hard v0.1.0
  printf '%s %s' "$d" "$rd"
}


READ=$(setup_push_repo)
REPO=${READ% *}
REMOTE=${READ##* }
expect_remote_nff_policy "$REMOTE" "scratch remote pins receive.denyNonFastForwards=true"

# --help
RC=0
OUT=$(bash "$PUSH_RELEASE" --help 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release --help"
expect_contains "Usage: push-release.sh"

# missing --tag → 64
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" 2>&1) && RC=0 || RC=$?
expect_rc 64 "push-release missing --tag"

# bad tag format → 64
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag notasemver 2>&1) && RC=0 || RC=$?
expect_rc 64 "push-release bad tag format"

# missing tag → 64
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag v9.9.9 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 64 "push-release missing tag"

# tag not at HEAD → 64
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag v0.0.9 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 64 "push-release tag not at HEAD"
expect_contains "points at"

REMOTE_BEFORE=$(git -C "$REMOTE" for-each-ref)

# detached HEAD → 64, remote unchanged
git -C "$REPO" checkout -q --detach
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 64 "push-release detached HEAD"
expect_contains "detached HEAD"
expect_contains "push-release: detached HEAD"
expect_contains "nothing pushed"
expect_not_contains "re-run /release"
REMOTE_AFTER=$(git -C "$REMOTE" for-each-ref)
[ "$REMOTE_BEFORE" = "$REMOTE_AFTER" ] && pass "detached HEAD leaves remote unchanged" || fail "remote changed on detached-HEAD failure"
git -C "$REPO" checkout -q master

# --print: one line, has --atomic, refs/heads/<branch>, refs/tags/v0.1.0; remote unchanged
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin --print 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release --print"
LINES=$(printf '%s\n' "$OUT" | wc -l)
[ "$LINES" -eq 1 ] && pass "--print is one line" || fail "--print produced $LINES lines: $OUT"
expect_contains "--atomic"
expect_contains "refs/heads/master"
expect_contains "refs/tags/v0.1.0"
REMOTE_AFTER=$(git -C "$REMOTE" for-each-ref)
[ "$REMOTE_BEFORE" = "$REMOTE_AFTER" ] && pass "--print leaves remote unchanged" || fail "--print changed remote"

# real push: remote gets branch + v0.1.0 tag, not junk / v0.0.9
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release real push"
expect_contains "pushed refs/heads/master"

LS=$(git ls-remote "$REMOTE")
HEAD_SHA=$(git -C "$REPO" rev-parse HEAD)
if grep -q "^$HEAD_SHA[[:space:]]refs/heads/master$" <<<"$LS"; then
  pass "remote branch matches HEAD"
else
  fail "remote branch mismatch: $LS"
fi
if grep -q "refs/tags/v0.1.0$" <<<"$LS"; then
  pass "remote has v0.1.0 tag"
else
  fail "remote missing v0.1.0 tag: $LS"
fi
if grep -q "refs/tags/junk" <<<"$LS"; then
  fail "remote unexpectedly has junk tag"
else
  pass "remote has no junk tag"
fi
if grep -q "refs/tags/v0.0.9" <<<"$LS"; then
  fail "remote unexpectedly has v0.0.9 tag"
else
  pass "remote has no v0.0.9 tag"
fi

# followTags regression (B1 review): push.followTags=true must not leak an
# unpushed annotated tag that is reachable from the branch/tag being pushed.
FT_REPO=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-followtags-XXXXXX")
git -C "$FT_REPO" init -q -b master
git -C "$FT_REPO" config user.email "test@example.com"
git -C "$FT_REPO" config user.name "Test"
printf 'x\n' >"$FT_REPO/f.txt"
write_changelog_section "$FT_REPO" "0.0.8" "base" "fixture"
git -C "$FT_REPO" add f.txt CHANGELOG.md
git -C "$FT_REPO" commit -q -m "fix: v0.0.8 — base"
git -C "$FT_REPO" tag -a v0.0.9-stale -m "stale annotated at HEAD~1"
printf 'y\n' >>"$FT_REPO/f.txt"
write_changelog_section "$FT_REPO" "0.1.0" "tip" "fixture"
git -C "$FT_REPO" add CHANGELOG.md
git -C "$FT_REPO" commit -qam "fix: v0.1.0 — tip"
git -C "$FT_REPO" tag v0.1.0
FT_REMOTE=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-followtags-remote-XXXXXX")
git init -b master -q --bare "$FT_REMOTE"
git -C "$FT_REMOTE" config receive.denyNonFastForwards true
expect_remote_nff_policy "$FT_REMOTE" "followTags remote pins receive.denyNonFastForwards=true"
git -C "$FT_REPO" remote add origin "$FT_REMOTE"
git -C "$FT_REPO" config push.followTags true
RC=0
OUT=$(cd "$FT_REPO" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release with push.followTags=true"
FT_LS=$(git ls-remote "$FT_REMOTE")
if grep -q "refs/tags/v0.0.9-stale" <<<"$FT_LS"; then
  fail "push.followTags leaked unpushed annotated tag v0.0.9-stale onto remote"
else
  pass "push.followTags=true does not leak an unpushed annotated tag"
fi
if grep -q "refs/tags/v0.1.0$" <<<"$FT_LS"; then
  pass "followTags fixture: intended tag v0.1.0 still pushed"
else
  fail "followTags fixture: intended tag v0.1.0 missing: $FT_LS"
fi
rm -rf "$FT_REPO" "$FT_REMOTE"

# Atomic: non-fast-forward push fails whole, tag not on remote, message names "Run by hand"
CLONE=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-clone-XXXXXX")
rmdir "$CLONE"
git clone -q "$REMOTE" "$CLONE" >/dev/null 2>&1
git -C "$CLONE" config user.email "test@example.com"
git -C "$CLONE" config user.name "Test"
printf 'z\n' >>"$CLONE/f.txt"
git -C "$CLONE" commit -qam "fix: v0.1.1 — from other clone"
NFF_REMOTE_BEFORE=$(git -C "$REMOTE" rev-parse refs/heads/master)
RC=0
OUT=$(git -C "$CLONE" push -q origin master 2>&1) && RC=0 || RC=$?
expect_rc 0 "NFF fixture preparatory clone push"
NFF_REMOTE_AFTER=$(git -C "$REMOTE" rev-parse refs/heads/master)
CLONE_HEAD=$(git -C "$CLONE" rev-parse HEAD)
if [ "$NFF_REMOTE_AFTER" = "$CLONE_HEAD" ] && [ "$NFF_REMOTE_AFTER" != "$NFF_REMOTE_BEFORE" ]; then
  pass "NFF fixture preparatory push advanced remote master"
else
  fail "NFF fixture preparatory push did not advance remote master: $NFF_REMOTE_BEFORE -> $NFF_REMOTE_AFTER (clone $CLONE_HEAD)"
fi

write_changelog_section "$REPO" "0.1.2" "nff fold" "fixture"
git -C "$REPO" add CHANGELOG.md
git -C "$REPO" commit -q -m "fix: v0.1.2 — nff fold"
git -C "$REPO" tag v0.1.2
RC=0
OUT=$(cd "$REPO" && bash "$PUSH_RELEASE" --tag v0.1.2 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 1 "push-release non-fast-forward"
expect_contains "Run by hand"
LS=$(git ls-remote "$REMOTE")
if grep -q "refs/tags/v0.1.2" <<<"$LS"; then
  fail "remote unexpectedly has v0.1.2 tag after failed atomic push"
else
  pass "remote has no v0.1.2 tag after failed atomic push"
fi

rm -rf "$REPO" "$REMOTE" "$CLONE"

# D2 mismatch: exit 1, remote unchanged, output has D2: + expected subject
MM=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-d2-XXXXXX")
git -C "$MM" init -q -b master
git -C "$MM" config user.email "test@example.com"
git -C "$MM" config user.name "Test"
printf 'x\n' >"$MM/f.txt"
write_changelog_section "$MM" "0.1.0" "correct lead" "fixture"
git -C "$MM" add f.txt CHANGELOG.md
git -C "$MM" commit -q -m "feat: v0.1.0 — wrong summary"
git -C "$MM" tag v0.1.0
MM_REMOTE=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-d2-remote-XXXXXX")
git init -b master -q --bare "$MM_REMOTE"
git -C "$MM_REMOTE" config receive.denyNonFastForwards true
expect_remote_nff_policy "$MM_REMOTE" "D2 remote pins receive.denyNonFastForwards=true"
git -C "$MM" remote add origin "$MM_REMOTE"
REMOTE_BEFORE=$(git -C "$MM_REMOTE" for-each-ref)
RC=0
OUT=$(cd "$MM" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 1 "push-release D2 mismatch"
expect_contains "D2:"
expect_contains "feat: v0.1.0 — correct lead"
REMOTE_AFTER=$(git -C "$MM_REMOTE" for-each-ref)
[ "$REMOTE_BEFORE" = "$REMOTE_AFTER" ] && pass "D2 mismatch leaves remote unchanged" || fail "D2 mismatch changed remote"
# --print skips D2 and still pushes nothing
RC=0
OUT=$(cd "$MM" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin --print 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release --print skips D2"
expect_contains "--atomic"
REMOTE_AFTER=$(git -C "$MM_REMOTE" for-each-ref)
[ "$REMOTE_BEFORE" = "$REMOTE_AFTER" ] && pass "--print on D2-mismatch still leaves remote unchanged" || fail "--print changed remote"
rm -rf "$MM" "$MM_REMOTE"

# CDT-825 pre-push fold-ticket seam: push-release.sh runs lead-summary.sh --check
# at the tag commit, so a fold subject that omits the id the CHANGELOG lead
# names is refused (exit 1) with the remote unchanged — the CDT-812 shipped
# close leg can never be starved by a pushed release commit.
FT2=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-foldticket-XXXXXX")
git -C "$FT2" init -q -b master
git -C "$FT2" config user.email "test@example.com"
git -C "$FT2" config user.name "Test"
printf 'x\n' >"$FT2/f.txt"
# lead names CDT-825 in its bold span; the inner " — " cuts the list from the
# normalized lead, so a D2-matching subject omits it (the f6353ca8 shape).
printf '%s\n' "# Changelog" "" "### v0.1.0" \
  "- **Ship the leg — the CDT-812 close (CDT-825)** — detail" >"$FT2/CHANGELOG.md"
git -C "$FT2" add f.txt CHANGELOG.md
git -C "$FT2" commit -q -m "feat: v0.1.0 — Ship the leg"
git -C "$FT2" tag v0.1.0
FT2_REMOTE=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-foldticket-remote-XXXXXX")
git init -b master -q --bare "$FT2_REMOTE"
git -C "$FT2_REMOTE" config receive.denyNonFastForwards true
expect_remote_nff_policy "$FT2_REMOTE" "fold-ticket remote pins receive.denyNonFastForwards=true"
git -C "$FT2" remote add origin "$FT2_REMOTE"
FT2_BEFORE=$(git -C "$FT2_REMOTE" for-each-ref)
RC=0
OUT=$(cd "$FT2" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 1 "push-release fold-ticket: subject omits CDT-825"
expect_contains "CDT-825"
FT2_AFTER=$(git -C "$FT2_REMOTE" for-each-ref)
[ "$FT2_BEFORE" = "$FT2_AFTER" ] && pass "fold-ticket refusal leaves remote unchanged" || fail "fold-ticket refusal changed remote"
if grep -q "refs/tags/v0.1.0" <<<"$(git ls-remote "$FT2_REMOTE")"; then
  fail "fold-ticket refusal pushed the tag"
else
  pass "fold-ticket refusal pushed no tag"
fi
# --print skips the seam and pushes nothing
RC=0
OUT=$(cd "$FT2" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin --print 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release fold-ticket --print skips the seam"
FT2_AFTER2=$(git -C "$FT2_REMOTE" for-each-ref)
[ "$FT2_BEFORE" = "$FT2_AFTER2" ] && pass "fold-ticket --print leaves remote unchanged" || fail "fold-ticket --print changed remote"
rm -rf "$FT2" "$FT2_REMOTE"

# Positive control: a lead whose bold span ends with (CDT-825) and a subject
# ending with the same list passes the seam (D2 + fold arm) and pushes.
FT3=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-foldticket-ok-XXXXXX")
git -C "$FT3" init -q -b master
git -C "$FT3" config user.email "test@example.com"
git -C "$FT3" config user.name "Test"
printf 'x\n' >"$FT3/f.txt"
printf '%s\n' "# Changelog" "" "### v0.1.0" \
  "- **Ship the leg (CDT-825)** — detail" >"$FT3/CHANGELOG.md"
git -C "$FT3" add f.txt CHANGELOG.md
git -C "$FT3" commit -q -m "feat: v0.1.0 — Ship the leg (CDT-825)"
git -C "$FT3" tag v0.1.0
FT3_REMOTE=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-foldticket-ok-remote-XXXXXX")
git init -b master -q --bare "$FT3_REMOTE"
git -C "$FT3_REMOTE" config receive.denyNonFastForwards true
expect_remote_nff_policy "$FT3_REMOTE" "fold-ticket-ok remote pins receive.denyNonFastForwards=true"
git -C "$FT3" remote add origin "$FT3_REMOTE"
RC=0
OUT=$(cd "$FT3" && bash "$PUSH_RELEASE" --tag v0.1.0 --remote origin 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release fold-ticket: subject ending (CDT-825) pushes"
expect_not_contains "fold subject omits"
if grep -q "refs/tags/v0.1.0" <<<"$(git ls-remote "$FT3_REMOTE")"; then
  pass "fold-ticket pass pushed the tag"
else
  fail "fold-ticket pass did not push the tag"
fi
rm -rf "$FT3" "$FT3_REMOTE"

# CDT-825 AC3 pre-commit seam: /release Step 5 runs lead-summary.sh --check --cached
# on the staged index (git show :CHANGELOG.md) and `|| exit 1` before git commit, so
# a fold subject that omits the id the staged lead names refuses the commit — no
# commit, tag, or push. The fixture runs that gate call directly; HEAD/tags/refs must
# stay where the base commit left them.
PC1=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-precommit-XXXXXX")
git -C "$PC1" init -q -b master
git -C "$PC1" config user.email "test@example.com"
git -C "$PC1" config user.name "Test"
printf 'x\n' >"$PC1/f.txt"
write_changelog_section "$PC1" "0.0.1" "baseline" "fixture"
git -C "$PC1" add f.txt CHANGELOG.md
git -C "$PC1" commit -q -m "fix: v0.0.1 — baseline"
PC1_HEAD=$(git -C "$PC1" rev-parse HEAD)
# The release section lives in the INDEX, not just the worktree: --cached reads the
# index. Lead names CDT-825; the inner " — " cuts the list from the normalized lead,
# so a D2-matching subject omits it (the f6353ca8 shape).
printf '%s\n' "# Changelog" "" "### v0.1.0" \
  "- **Ship the leg — the CDT-812 close (CDT-825)** — detail" \
  "" "### v0.0.1" "- **baseline** — fixture" >"$PC1/CHANGELOG.md"
git -C "$PC1" add CHANGELOG.md
RC=0
OUT=$(cd "$PC1" && bash "$LEAD_SUMMARY" --check --cached 0.1.0 "feat: v0.1.0 — Ship the leg" 2>&1) && RC=0 || RC=$?
expect_rc 1 "Step 5 pre-commit --check --cached: staged lead names CDT-825, subject omits it"
expect_contains "CDT-825"
expect_contains "fold subject omits shipped ticket(s): CDT-825"
[ "$(git -C "$PC1" rev-parse HEAD)" = "$PC1_HEAD" ] && pass "pre-commit refusal commits nothing" || fail "pre-commit refusal moved HEAD"
if [ -z "$(git -C "$PC1" tag -l)" ]; then
  pass "pre-commit refusal creates no tag"
else
  fail "pre-commit refusal created a tag: $(git -C "$PC1" tag -l)"
fi
if grep -Fxq CHANGELOG.md <<<"$(git -C "$PC1" diff --cached --name-only)"; then
  pass "pre-commit refusal leaves the staged CHANGELOG in the index"
else
  fail "pre-commit refusal mutated the index"
fi
rm -rf "$PC1"

# Positive control: the staged lead ends with (CDT-825) and the subject ends with the
# same list → the same --check --cached call exits 0 and the fold commit proceeds.
PC2=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-precommit-ok-XXXXXX")
git -C "$PC2" init -q -b master
git -C "$PC2" config user.email "test@example.com"
git -C "$PC2" config user.name "Test"
printf 'x\n' >"$PC2/f.txt"
write_changelog_section "$PC2" "0.0.1" "baseline" "fixture"
git -C "$PC2" add f.txt CHANGELOG.md
git -C "$PC2" commit -q -m "fix: v0.0.1 — baseline"
printf '%s\n' "# Changelog" "" "### v0.1.0" \
  "- **Ship the leg (CDT-825)** — detail" \
  "" "### v0.0.1" "- **baseline** — fixture" >"$PC2/CHANGELOG.md"
git -C "$PC2" add CHANGELOG.md
RC=0
OUT=$(cd "$PC2" && bash "$LEAD_SUMMARY" --check --cached 0.1.0 "feat: v0.1.0 — Ship the leg (CDT-825)" 2>&1) && RC=0 || RC=$?
expect_rc 0 "Step 5 pre-commit --check --cached: subject ending (CDT-825) passes"
expect_not_contains "fold subject omits"
git -C "$PC2" commit -q -m "feat: v0.1.0 — Ship the leg (CDT-825)"
PC2_SUBJECT=$(git -C "$PC2" log -1 --format=%s)
[ "$PC2_SUBJECT" = "feat: v0.1.0 — Ship the leg (CDT-825)" ] \
  && pass "pre-commit pass commits the fold with the ticket id" \
  || fail "pre-commit pass committed the wrong subject: $PC2_SUBJECT"
rm -rf "$PC2"

# CDT-633 P5 / AC-4: a pre-release tag round-trips the D2 tag-compare path.
# push-release.sh keeps the --tag suffix arm and passes the full tag version
# (2.0.0-pre.2) to lead-summary.sh --check --from-commit, so the fold it accepts
# is the canonical arc form: heading `### v2.0.0-pre.2`, subject
# `feat: v2.0.0-pre.2 — …` (SPEC-010 P1). No push: the only remote is a path
# that does not exist, so git push fails after D2 runs and there is nothing to
# push to.
PRE=$(mktemp -d "${TMPDIR:-/tmp}/ship-steps-pre-XXXXXX")
git -C "$PRE" init -q -b master
git -C "$PRE" config user.email "test@example.com"
git -C "$PRE" config user.name "Test"
printf 'x\n' >"$PRE/f.txt"
write_changelog_section "$PRE" "2.0.0-pre.2" "control plane arc" "fixture"
git -C "$PRE" add f.txt CHANGELOG.md
git -C "$PRE" commit -q -m "feat: v2.0.0-pre.2 — control plane arc"
git -C "$PRE" tag v2.0.0-pre.2
PRE_NOWHERE="$PRE/no-such-remote"
RC=0
OUT=$(cd "$PRE" && bash "$PUSH_RELEASE" --tag v2.0.0-pre.2 --remote "$PRE_NOWHERE" 2>&1) && RC=0 || RC=$?
expect_rc 1 "push-release pre tag: D2 passes, only the push fails"
expect_not_contains "does not match vX.Y.Z"
expect_not_contains "D2:"
expect_contains "Run by hand"
if [ -z "$(git -C "$PRE" remote)" ]; then
  pass "pre-tag fixture has no remote: nothing could be pushed"
else
  fail "pre-tag fixture has a remote configured"
fi

# Negative control: the same arc tag with a core-only subject (no -pre.N) is a
# full-version mismatch — D2 fires and prints the full expected subject.
git -C "$PRE" commit -q --amend -m "feat: v2.0.0 — control plane arc"
git -C "$PRE" tag -f v2.0.0-pre.2 >/dev/null 2>&1
RC=0
OUT=$(cd "$PRE" && bash "$PUSH_RELEASE" --tag v2.0.0-pre.2 --remote "$PRE_NOWHERE" 2>&1) && RC=0 || RC=$?
expect_rc 1 "push-release pre tag D2 mismatch (core-only subject)"
expect_contains "D2:"
expect_contains "feat: v2.0.0-pre.2 — control plane arc"
expect_not_contains "Run by hand"

# --print on the pre tag: full tag name in the push command, pushes nothing
RC=0
OUT=$(cd "$PRE" && bash "$PUSH_RELEASE" --tag v2.0.0-pre.2 --remote origin --print 2>&1) && RC=0 || RC=$?
expect_rc 0 "push-release --print pre tag"
expect_contains "refs/tags/v2.0.0-pre.2"
expect_contains "refs/heads/master"
rm -rf "$PRE"

# ============ CDT-827: Step 4.15 fixture release (AC4 / AC5) ================
# A fixture release whose fold bumps only two surfaces must fail the pre-tag
# version-surface check naming package.json — and the gate runs BEFORE the
# commit, so the fixture gets no fold commit and no tag. The same fixture with
# all three bumped passes, commits, and tags.
make_surfaces_repo() { # make_surfaces_repo <ver> — all three surfaces at <ver>
  local ver="$1" d
  d=$(mktemp -d "${TMPDIR:-/tmp}/ver-fold-XXXXXX")
  git -C "$d" init -q -b master
  git -C "$d" config user.email "test@example.com"
  git -C "$d" config user.name "Test"
  {
    printf '# Changelog\n\n'
    printf '### v%s\n- **baseline** — fixture\n' "$ver"
  } >"$d/CHANGELOG.md"
  mkdir -p "$d/.claude-plugin"
  printf '{\n  "name": "dev-team",\n  "version": "%s"\n}\n' "$ver" \
    >"$d/.claude-plugin/plugin.json"
  printf '{\n  "name": "claude-dev-team",\n  "version": "%s"\n}\n' "$ver" \
    >"$d/package.json"
  printf 'x\n' >"$d/README.md"
  git -C "$d" add -A
  git -C "$d" commit -qm "fix: v$ver — baseline"
  git -C "$d" tag "v$ver"
  printf '%s\n' "$d"
}

fold_changelog() { # fold_changelog <dir> <ver> — prepend the new section
  {
    printf '# Changelog\n\n'
    printf '### v%s\n- **fixture fold** — detail (CDT-827)\n\n' "$2"
    printf '### v2.9.36\n- **baseline** — fixture\n'
  } >"$1/CHANGELOG.md"
}

fold_plugin() { # fold_plugin <dir> <ver>
  printf '{\n  "name": "dev-team",\n  "version": "%s"\n}\n' "$2" \
    >"$1/.claude-plugin/plugin.json"
}

fold_package() { # fold_package <dir> <ver>
  printf '{\n  "name": "claude-dev-team",\n  "version": "%s"\n}\n' "$2" \
    >"$1/package.json"
}

FOLD=$(make_surfaces_repo 2.9.36)
fold_changelog "$FOLD" 2.9.37
fold_plugin "$FOLD" 2.9.37
RC=0
OUT=$(cd "$FOLD" && bash "$CHECK_VERSIONS" 2>&1) && RC=0 || RC=$?
expect_rc 1 "two-surface fold fails the Step 4.15 pre-tag gate"
expect_contains "mismatched surface(s): package.json"
FOLD_COUNT=$(git -C "$FOLD" rev-list --count HEAD)
FOLD_TAG=$(git -C "$FOLD" tag --list 'v*')
if [ "$FOLD_COUNT" = "1" ] && [ "$FOLD_TAG" = "v2.9.36" ]; then
  pass "the refused fold created no commit and no tag"
else
  fail "the refused fold moved refs: commits=$FOLD_COUNT tags=[$FOLD_TAG]"
fi

# The same fixture with the third surface bumped passes, then commits + tags.
fold_package "$FOLD" 2.9.37
RC=0
OUT=$(cd "$FOLD" && bash "$CHECK_VERSIONS" 2>&1) && RC=0 || RC=$?
expect_rc 0 "three-surface fold passes the Step 4.15 gate"
expect_contains "version-surfaces: ok"
git -C "$FOLD" add CHANGELOG.md .claude-plugin/plugin.json package.json README.md
git -C "$FOLD" commit -qm "fix: v2.9.37 — fixture fold (CDT-827)"
git -C "$FOLD" tag v2.9.37
FOLD_COUNT=$(git -C "$FOLD" rev-list --count HEAD)
FOLD_TAG=$(git -C "$FOLD" tag --list 'v*' | tr '\n' ' ')
if [ "$FOLD_COUNT" = "2" ] && [ "$FOLD_TAG" = "v2.9.36 v2.9.37 " ]; then
  pass "the passing fold commits and tags"
else
  fail "the passing fold did not ship: commits=$FOLD_COUNT tags=[$FOLD_TAG]"
fi
rm -rf "$FOLD"

# Step 4.15 wiring in the /release skill: the section exists, resolves the
# checker through plugin-dir.sh, and halts on non-zero.
SKILL_MD="$REPO_ROOT/skills/release/SKILL.md"
if grep -qF '## Step 4.15: Version-surface consistency gate (pre-commit gate)' "$SKILL_MD"; then
  pass "SKILL.md declares Step 4.15"
else
  fail "SKILL.md has no Step 4.15 version-surface gate section"
fi
GATE_FENCE=$(awk '/^## Step 4.15:/ {grab=1; print; next}
                 /^## / {if (grab) exit}
                 grab {print}' "$SKILL_MD")
for needle in 'plugin-dir.sh" file skills/release/check-version-surfaces.sh' \
              'bash "$CHECK_VERSION_SURFACES" || exit 1' \
              'Do NOT commit, tag, or push'; do
  if grep -qF -- "$needle" <<<"$GATE_FENCE"; then
    pass "Step 4.15 fence holds: $needle"
  else
    fail "Step 4.15 fence missing: $needle"
  fi
done

# =========================== static (AC A) ====================================

STATIC_DIR="$REPO_ROOT/skills/release $REPO_ROOT/skills/release-train"
HITS=$(grep -rEn 'push[^|]*--tags' $STATIC_DIR --include='*.sh' --include='*.md' 2>/dev/null |
  grep -Ev '(^|/)(test[^/]*\.sh|[^/]*-test\.sh)(:|$)' |
  grep -Ev '/fixtures/')
if [ -z "$HITS" ]; then
  pass "no push --tags literal outside test/fixtures"
else
  fail "push --tags literal found: $HITS"
fi

echo "PASS=$PASS FAIL=$FAIL"
if [ "$FAIL" -eq 0 ]; then
  exit 0
else
  exit 1
fi
