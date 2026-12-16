#!/usr/bin/env bash
# skills/lib/git-safety-test.sh — unit tests for git-safety.sh (SPEC-025 M17, AC A, AC B).
# Run: bash skills/lib/git-safety-test.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
LIB="$HERE/git-safety.sh"
# shellcheck source=../../tests/lib/hermetic.sh
. "$HERE/../../tests/lib/hermetic.sh"
hermetic_init
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_NOSYSTEM=1
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE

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

gs() { # <dir> <sub> [args...]
  local d="$1"; shift
  bash "$LIB" -C "$d" "$@" 2>"$WORK/.last_stderr"
}

new_repo() {
  local d="$1"
  mkdir -p "$d"
  ( cd "$d" && git init -b master -q && git symbolic-ref HEAD refs/heads/master ) >/dev/null 2>&1
}

commit_all() {
  local d="$1" msg="$2"
  ( cd "$d" && git add -A && git commit -q -m "$msg" ) >/dev/null 2>&1
}

rev() { ( cd "$1" && git rev-parse "$2" ) 2>/dev/null; }

# ============================================================================
# is-clean
# ============================================================================

d="$WORK/ic_clean"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
gs "$d" is-clean; assert_eq "is-clean: clean tree" "0" "$?"

d="$WORK/ic_staged"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
printf 'b\n' > "$d/b.txt"; ( cd "$d" && git add b.txt ) >/dev/null 2>&1
gs "$d" is-clean; assert_eq "is-clean: staged addition -> dirty" "1" "$?"

d="$WORK/ic_unstaged"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
printf 'a2\n' > "$d/a.txt"
gs "$d" is-clean; assert_eq "is-clean: unstaged edit -> dirty" "1" "$?"

d="$WORK/ic_untracked"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
printf 'x\n' > "$d/user-notes.txt"
gs "$d" is-clean; assert_eq "is-clean: untracked -> dirty (default)" "1" "$?"
gs "$d" is-clean --tracked-only; assert_eq "is-clean --tracked-only: untracked ignored -> clean" "0" "$?"

d="$WORK/ic_ignored"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; printf 'ignored-file\n' > "$d/.gitignore"; commit_all "$d" "c1"
printf 'x\n' > "$d/ignored-file"
gs "$d" is-clean; assert_eq "is-clean: ignored file not counted" "0" "$?"

d="$WORK/ic_ignstaged1"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
printf 'x\n' > "$d/user-notes.txt"; ( cd "$d" && git add user-notes.txt ) >/dev/null 2>&1
gs "$d" is-clean --ignore-staged; assert_eq "is-clean --ignore-staged: pure staged add -> clean" "0" "$?"

d="$WORK/ic_ignstaged2"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
printf 'x\n' > "$d/user-notes.txt"; ( cd "$d" && git add user-notes.txt ) >/dev/null 2>&1
printf 'x2\n' >> "$d/user-notes.txt"
gs "$d" is-clean --ignore-staged; assert_eq "is-clean --ignore-staged: staged+unstaged edit -> dirty" "1" "$?"

d="$WORK/ic_excl"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
mkdir -p "$d/excl-dir"; printf 'x\n' > "$d/excl-dir/f.txt"
printf 'x\n' > "$d/excl-file.txt"
gs "$d" is-clean -- excl-dir excl-file.txt; assert_eq "is-clean: excluded dir+file -> clean" "0" "$?"
gs "$d" is-clean -- excl-dir; assert_eq "is-clean: only dir excluded, file still counted -> dirty" "1" "$?"

gs "$WORK/ic_clean" is-clean -- /absolute; assert_eq "is-clean: absolute exclude -> usage 64" "64" "$?"
gs "$WORK/ic_clean" is-clean -- ':weird'; assert_eq "is-clean: exclude starting ':' -> usage 64" "64" "$?"
gs "$WORK/ic_clean" bogus-sub; assert_eq "unknown subcommand -> usage 64" "64" "$?"
gs "$WORK/ic_clean" is-merged onlyonearg; assert_eq "is-merged: missing arg -> usage 64" "64" "$?"

# ============================================================================
# is-merged
# ============================================================================

d="$WORK/im_ancestor"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"; commit_all "$d" "c1"
early=$(rev "$d" HEAD)
printf 'l1\nl2\n' > "$d/f.txt"; commit_all "$d" "c2"
base=$(rev "$d" HEAD)
gs "$d" is-merged "$early" "$base"; assert_eq "is-merged: L1 ancestor" "0" "$?"

d="$WORK/im_cherry"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"; commit_all "$d" "base"
anc=$(rev "$d" HEAD)
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'l1\nl2\n' > "$d/f.txt"; commit_all "$d" "feat c1"
feat_tip=$(rev "$d" HEAD)
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
printf 'l1\nl2\n' > "$d/f.txt"; commit_all "$d" "same change on master"
base_tip=$(rev "$d" HEAD)
gs "$d" is-merged "$feat_tip" "$base_tip"; assert_eq "is-merged: L2 cherry-picked (patch-equivalent)" "0" "$?"

d="$WORK/im_l3"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"; commit_all "$d" "base"
anc=$(rev "$d" HEAD)
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'l1\nl2\n' > "$d/f.txt"; commit_all "$d" "feat c1"
printf 'l1\nl2\nl3\n' > "$d/f.txt"; commit_all "$d" "feat c2"
feat_tip=$(rev "$d" HEAD)
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
( cd "$d" && git merge --squash feat -q ) >/dev/null 2>&1
commit_all "$d" "squash"
base_tip=$(rev "$d" HEAD)
gs "$d" is-merged "$feat_tip" "$base_tip"; assert_eq "is-merged: L3 synthetic squash-merged" "0" "$?"

# squash-then-base-diverged: amend the squash commit so its tree no longer
# matches feat_tip's tree/patch.
printf 'l1\nl2\nl3\nEXTRA\n' > "$d/f.txt"
( cd "$d" && git add -A && git commit -q --amend -m "squash diverged" ) >/dev/null 2>&1
base_tip_diverged=$(rev "$d" HEAD)
gs "$d" is-merged "$feat_tip" "$base_tip_diverged"; assert_eq "is-merged: squash-then-base-diverged -> fail closed" "1" "$?"

d="$WORK/im_unmerged"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"; commit_all "$d" "base"
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'l1\nunique-change\n' > "$d/f.txt"; commit_all "$d" "feat c1"
feat_tip=$(rev "$d" HEAD)
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
base_tip=$(rev "$d" HEAD)
gs "$d" is-merged "$feat_tip" "$base_tip"; assert_eq "is-merged: unmerged -> 1" "1" "$?"

gs "$WORK/im_unmerged" is-merged "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef" "master"
assert_eq "is-merged: unresolvable ref -> fail closed (1)" "1" "$?"


# --- evil merge: unique change inside a merge commit (CDT-544) ---------------
# feat sits at the fork point, master moves on, and feat's tip becomes a
# merge commit carrying unique content no commit records. Plain git cherry
# prints no '+' (merge commits are ignored) — the old L2 read that as merged
# and safe-delete-branch could delete the branch. A merge tip must be
# decided on the tree.

d="$WORK/evil_merged"; new_repo "$d"
printf 'base\n' > "$d/f.txt"; commit_all "$d" "c0"
( cd "$d" && git branch feat ) >/dev/null 2>&1
printf 'base\ngmaster\n' > "$d/f.txt"; commit_all "$d" "B"
( cd "$d" && git checkout -q feat ) >/dev/null 2>&1
( cd "$d" && git merge --no-ff --no-commit master ) >/dev/null 2>&1
printf 'base\ngmaster\nevil\n' > "$d/f.txt"
( cd "$d" && git add f.txt && git commit -q -m "evil merge" ) >/dev/null 2>&1
# Precondition: the tip really is a merge commit.
assert_eq "evil-merge: fixture tip has 2 parents" "2" "$(($(git -C "$d" rev-list --parents -n 1 feat | wc -w) - 1))"
# Precondition: plain git cherry prints no '+' (the old-L2 trap).
assert_eq "evil-merge: fixture cherry plus count is 0" "0" "$(git -C "$d" cherry master feat | grep -c '^+' || true)"
gs "$d" is-merged feat master
assert_eq "evil-merge: unique change inside merge tip -> 1" "1" "$?"

# Control: the same shape with no extra content — a clean merge tip whose
# tree equals the fork point's tree is merged.
d="$WORK/clean_merge_tip"; new_repo "$d"
printf 'base\n' > "$d/f.txt"; commit_all "$d" "c0"
( cd "$d" && git branch feat ) >/dev/null 2>&1
printf 'base\ngmaster\n' > "$d/f.txt"; commit_all "$d" "B"
( cd "$d" && git checkout -q feat ) >/dev/null 2>&1
( cd "$d" && git merge --no-ff -m "clean merge" master ) >/dev/null 2>&1
assert_eq "evil-merge: clean fixture tip has 2 parents" "2" "$(($(git -C "$d" rev-list --parents -n 1 feat | wc -w) - 1))"
gs "$d" is-merged feat master
assert_eq "evil-merge: clean merge tip with no unique content -> 0" "0" "$?"

d="$WORK/im_notarepo"; mkdir -p "$d"
gs "$d" is-merged HEAD HEAD; assert_eq "is-merged: not a repo -> fail closed (1)" "1" "$?"

# ============================================================================
# is-pushed
# ============================================================================

d="$WORK/ip_noorigin"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
gs "$d" is-pushed HEAD; assert_eq "is-pushed: no origin -> 1" "1" "$?"

d="$WORK/ip_work"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
origin="$WORK/ip_origin.git"
( git init -b master -q --bare "$origin" ) >/dev/null 2>&1
( cd "$d" && git remote add origin "$origin" && git push -q origin master && git remote set-head origin master ) >/dev/null 2>&1
gs "$d" is-pushed HEAD; assert_eq "is-pushed: origin/HEAD contains ref" "0" "$?"

printf 'b\n' > "$d/b.txt"; commit_all "$d" "c2 unpushed"
gs "$d" is-pushed HEAD; assert_eq "is-pushed: local commit ahead of origin -> 1" "1" "$?"

d="$WORK/ip_upstream"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
origin2="$WORK/ip_origin2.git"
( git init -b master -q --bare "$origin2" ) >/dev/null 2>&1
( cd "$d" && git remote add origin "$origin2" && git push -q origin master:unrelated-branch ) >/dev/null 2>&1
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'b\n' > "$d/b.txt"; commit_all "$d" "feat c1"
( cd "$d" && git push -q origin feat:tracked-elsewhere && git branch -q --set-upstream-to=origin/tracked-elsewhere feat ) >/dev/null 2>&1
( cd "$d" && git remote set-head origin unrelated-branch ) >/dev/null 2>&1
gs "$d" is-pushed HEAD; assert_eq "is-pushed: origin/HEAD does not contain -> falls to upstream, contains -> 0" "0" "$?"

# ============================================================================
# safe-delete-branch
# ============================================================================

d="$WORK/sdb"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
base=$(rev "$d" HEAD)
( cd "$d" && git checkout -q -b merged-branch ) >/dev/null 2>&1
printf 'b\n' > "$d/b.txt"; commit_all "$d" "merged c1"
( cd "$d" && git checkout -q master && git merge -q merged-branch ) >/dev/null 2>&1
gs "$d" safe-delete-branch merged-branch master
assert_eq "safe-delete-branch: merged -> deleted (rc0)" "0" "$?"
( cd "$d" && git show-ref --verify --quiet refs/heads/merged-branch )
assert_eq "safe-delete-branch: merged branch ref gone" "1" "$?"

( cd "$d" && git checkout -q -b unmerged-branch ) >/dev/null 2>&1
printf 'c\n' > "$d/c.txt"; commit_all "$d" "unmerged c1"
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
gs "$d" safe-delete-branch unmerged-branch master
assert_eq "safe-delete-branch: unmerged -> refused (rc1)" "1" "$?"
( cd "$d" && git show-ref --verify --quiet refs/heads/unmerged-branch )
assert_eq "safe-delete-branch: unmerged branch ref kept" "0" "$?"

# H2: a tag named like the branch, pointing at a merged commit, must not
# make an unmerged same-named branch look merged.
d="$WORK/sdb_tagcollision"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
( cd "$d" && git tag x ) >/dev/null 2>&1
( cd "$d" && git checkout -q -b x ) >/dev/null 2>&1
printf 'b\n' > "$d/b.txt"; commit_all "$d" "unmerged c1 on branch x"
unmerged_commit=$(rev "$d" HEAD)
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
gs "$d" safe-delete-branch x master
assert_eq "safe-delete-branch (H2): tag/branch name collision -> refused (rc1)" "1" "$?"
( cd "$d" && git show-ref --verify --quiet refs/heads/x )
assert_eq "safe-delete-branch (H2): branch x survives the tag collision" "0" "$?"
assert_eq "safe-delete-branch (H2): unmerged commit still reachable from branch x" "$unmerged_commit" "$(rev "$d" refs/heads/x)"

# ============================================================================
# safe-reset --stage
# ============================================================================

setup_stage_fixture() {
  local d="$1"
  new_repo "$d"
  printf 'keep\n' > "$d/keep2.txt"
  printf 'outside\n' > "$d/outside.txt"
  printf 'todelete\n' > "$d/todelete.txt"
  commit_all "$d" "base"
  ( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
  printf 'keep-changed\n' > "$d/keep2.txt"
  printf 'added\n' > "$d/added.txt"
  rm -f "$d/todelete.txt"
  commit_all "$d" "feat changes"
  ( cd "$d" && git checkout -q master ) >/dev/null 2>&1
}

d="$WORK/stage_ok"; setup_stage_fixture "$d"
base_sha=$(rev "$d" HEAD)
( cd "$d" && git merge --squash feat -q ) >/dev/null 2>&1
staged_tree=$( cd "$d" && git write-tree )
printf 'noise\n' > "$d/untracked-notes.txt"
printf 'dirty\n' > "$d/outside.txt"
gs "$d" safe-reset --stage "$base_sha" "$staged_tree"
assert_eq "safe-reset --stage: success rc0" "0" "$?"
assert_eq "safe-reset --stage: HEAD unchanged" "$base_sha" "$(rev "$d" HEAD)"
assert_eq "safe-reset --stage: modified path restored" "keep" "$(cat "$d/keep2.txt" 2>/dev/null)"
[ -e "$d/added.txt" ] && fail "safe-reset --stage: added path removed" "still present" || pass "safe-reset --stage: added path removed"
assert_eq "safe-reset --stage: deleted path restored" "todelete" "$(cat "$d/todelete.txt" 2>/dev/null)"
assert_eq "safe-reset --stage: untracked outside file survives" "noise" "$(cat "$d/untracked-notes.txt" 2>/dev/null)"
assert_eq "safe-reset --stage: dirty tracked file outside set survives" "dirty" "$(cat "$d/outside.txt" 2>/dev/null)"

d="$WORK/stage_headmismatch"; setup_stage_fixture "$d"
base_sha=$(rev "$d" HEAD)
( cd "$d" && git merge --squash feat -q ) >/dev/null 2>&1
staged_tree=$( cd "$d" && git write-tree )
( cd "$d" && git reset -q --hard ) >/dev/null 2>&1
printf 'unrelated\n' >> "$d/outside.txt"; commit_all "$d" "moved HEAD"
gs "$d" safe-reset --stage "$base_sha" "$staged_tree"
assert_eq "safe-reset --stage: HEAD mismatch -> refused (rc1)" "1" "$?"

d="$WORK/stage_editedset"; setup_stage_fixture "$d"
base_sha=$(rev "$d" HEAD)
( cd "$d" && git merge --squash feat -q ) >/dev/null 2>&1
staged_tree=$( cd "$d" && git write-tree )
printf 'further-edit\n' >> "$d/keep2.txt"
pre_call_write_tree=$( cd "$d" && git write-tree )
pre_call_diff_cached=$( cd "$d" && git diff --cached )
gs "$d" safe-reset --stage "$base_sha" "$staged_tree"
assert_eq "safe-reset --stage: edited set path -> refused (rc1)" "1" "$?"
assert_eq "safe-reset --stage: refused -> HEAD still unchanged" "$base_sha" "$(rev "$d" HEAD)"
post_call_write_tree=$( cd "$d" && git write-tree )
post_call_diff_cached=$( cd "$d" && git diff --cached )
assert_eq "safe-reset --stage: refused -> index (write-tree) unchanged (H1)" "$pre_call_write_tree" "$post_call_write_tree"
assert_eq "safe-reset --stage: refused -> staged diff unchanged (H1)" "$pre_call_diff_cached" "$post_call_diff_cached"

# H1 (isolated): a changed set with NO deleted path, so a buggy
# `update-index --refresh -- <paths>` cannot abort on a missing file and
# silently stages the further edit instead.
d="$WORK/stage_editedset_modonly"; new_repo "$d"
printf 'keep\n' > "$d/keep2.txt"; commit_all "$d" "base"
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'keep-changed\n' > "$d/keep2.txt"; commit_all "$d" "feat changes"
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
base_sha=$(rev "$d" HEAD)
( cd "$d" && git merge --squash feat -q ) >/dev/null 2>&1
staged_tree=$( cd "$d" && git write-tree )
printf 'keep-changed\nfurther-edit\n' > "$d/keep2.txt"
pre_call_write_tree=$( cd "$d" && git write-tree )
pre_call_diff_cached=$( cd "$d" && git diff --cached )
gs "$d" safe-reset --stage "$base_sha" "$staged_tree"
assert_eq "safe-reset --stage (H1, modify-only set): edited set path -> refused (rc1)" "1" "$?"
post_call_write_tree=$( cd "$d" && git write-tree )
post_call_diff_cached=$( cd "$d" && git diff --cached )
assert_eq "safe-reset --stage (H1, modify-only set): index (write-tree) unchanged" "$pre_call_write_tree" "$post_call_write_tree"
assert_eq "safe-reset --stage (H1, modify-only set): staged diff unchanged" "$pre_call_diff_cached" "$post_call_diff_cached"

d="$WORK/stage_untracked_at_deleted"; setup_stage_fixture "$d"
base_sha=$(rev "$d" HEAD)
( cd "$d" && git merge --squash feat -q ) >/dev/null 2>&1
staged_tree=$( cd "$d" && git write-tree )
printf 'unrelated-untracked-content\n' > "$d/todelete.txt"
gs "$d" safe-reset --stage "$base_sha" "$staged_tree"
assert_eq "safe-reset --stage: untracked file at squash-deleted path -> refused (rc1)" "1" "$?"
assert_eq "safe-reset --stage: untracked file at deleted path is not overwritten" "unrelated-untracked-content" "$(cat "$d/todelete.txt" 2>/dev/null)"

# D3: safe-reset --stage on an empty changed set (base_sha == staged_tree)
# must still remove SQUASH_MSG (M17 item 7 applies to both forms).
d="$WORK/stage_empty_set"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "base"
base_sha=$(rev "$d" HEAD)
same_tree=$( cd "$d" && git write-tree )
squash_msg_path="$d/$(cd "$d" && git rev-parse --git-path SQUASH_MSG)"
printf 'leftover squash msg\n' > "$squash_msg_path"
gs "$d" safe-reset --stage "$base_sha" "$same_tree"
assert_eq "safe-reset --stage (D3): empty changed set -> rc0" "0" "$?"
[ -f "$squash_msg_path" ] && fail "safe-reset --stage (D3): SQUASH_MSG removed on empty set" "still present" || pass "safe-reset --stage (D3): SQUASH_MSG removed on empty set"

# ============================================================================
# safe-reset --clean-at
# ============================================================================

d="$WORK/cleanat_conflict"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"
printf 'orig\n' > "$d/user-notes.txt"
commit_all "$d" "base"
sha_before=$(rev "$d" HEAD)
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'l1-feat\n' > "$d/f.txt"; commit_all "$d" "feat conflicting"
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
printf 'l1-master\n' > "$d/f.txt"; commit_all "$d" "master conflicting"
sha_before2=$(rev "$d" HEAD)
( cd "$d" && git merge --squash feat ) >/dev/null 2>&1
squash_rc=$?
[ "$squash_rc" -ne 0 ] && pass "cleanat: squash produced a real conflict" || fail "cleanat: squash produced a real conflict" "rc=$squash_rc"
gs "$d" safe-reset --clean-at "$sha_before2"
assert_eq "safe-reset --clean-at: rc0 after conflict" "0" "$?"
assert_eq "safe-reset --clean-at: HEAD unchanged" "$sha_before2" "$(rev "$d" HEAD)"
assert_eq "safe-reset --clean-at: untracked file survives" "orig" "$(cat "$d/user-notes.txt" 2>/dev/null)"
gs "$d" is-clean --tracked-only; assert_eq "safe-reset --clean-at: index/worktree clean after reset" "0" "$?"

d="$WORK/cleanat_mismatch"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"; commit_all "$d" "base"
sha_before=$(rev "$d" HEAD)
printf 'l1\nl2\n' > "$d/f.txt"; commit_all "$d" "moved on"
pre_call_sha=$(rev "$d" HEAD)
gs "$d" safe-reset --clean-at "$sha_before"
assert_eq "safe-reset --clean-at: HEAD mismatch -> refused (rc1)" "1" "$?"
assert_eq "safe-reset --clean-at: refused -> HEAD unchanged" "$pre_call_sha" "$(rev "$d" HEAD)"
[ -f "$d/f.txt" ] && [ "$(cat "$d/f.txt")" = "l1
l2" ] && pass "safe-reset --clean-at: refused -> content unchanged" || fail "safe-reset --clean-at: refused -> content unchanged" "changed"

# --- --clean-at with an expected tree (CDT-543 attestation) -----------------

d="$WORK/cleanat_attested"; new_repo "$d"
printf 'l1\n' > "$d/f.txt"
printf 'notes\n' > "$d/notes.txt"
commit_all "$d" "base"
sha_base=$(rev "$d" HEAD)
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'l1-feat\n' > "$d/f.txt"; commit_all "$d" "feat"
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
# Prior-clean gate holds here: record the squash-staged tree like §4 does.
( cd "$d" && git merge --squash feat ) >/dev/null 2>&1
staged_tree=$(cd "$d" && git write-tree)
[ -n "$staged_tree" ] && pass "cleanat-attested: staged tree recorded" || fail "cleanat-attested: staged tree recorded" "empty"

# Attested reset with matching index+worktree: reset proceeds.
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree"
assert_eq "cleanat-attested: matching state rc0" "0" "$?"
assert_eq "cleanat-attested: HEAD unchanged" "$sha_base" "$(rev "$d" HEAD)"
gs "$d" is-clean --tracked-only; assert_eq "cleanat-attested: clean after reset" "0" "$?"

# Re-squash, then a tracked edit lands in the working tree: refused, no reset.
( cd "$d" && git merge --squash feat ) >/dev/null 2>&1
staged_tree2=$(cd "$d" && git write-tree)
printf 'user edit\n' >> "$d/f.txt"
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree2"
assert_eq "cleanat-attested: worktree drift refused (rc1)" "1" "$?"
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree2"
grep -q 'working tree drifted' "$WORK/.last_stderr"; assert_eq "cleanat-attested: worktree drift stderr" "0" "$?"
assert_eq "cleanat-attested: user edit survived" "user edit" "$(sed -n '2p' "$d/f.txt")"
# A tracked edit OUTSIDE the squash path set is caught too (whole-tree check).
( cd "$d" && git reset -q --hard ) >/dev/null 2>&1
( cd "$d" && git merge --squash feat ) >/dev/null 2>&1
staged_tree2b=$(cd "$d" && git write-tree)
printf 'sibling edit\n' > "$d/notes.txt"
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree2b"
assert_eq "cleanat-attested: sibling-file worktree drift refused (rc1)" "1" "$?"
grep -q 'working tree drifted' "$WORK/.last_stderr"; assert_eq "cleanat-attested: sibling-file drift stderr" "0" "$?"
assert_eq "cleanat-attested: sibling edit survived" "sibling edit" "$(cat "$d/notes.txt")"

# Index drift (something staged after the fingerprint): refused.
( cd "$d" && git reset -q --hard ) >/dev/null 2>&1
( cd "$d" && git merge --squash feat ) >/dev/null 2>&1
staged_tree3=$(cd "$d" && git write-tree)
printf 'staged-drift\n' > "$d/extra.txt"
( cd "$d" && git add extra.txt ) >/dev/null 2>&1
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree3"
assert_eq "cleanat-attested: index drift refused (rc1)" "1" "$?"
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree3"
grep -q 'index drifted' "$WORK/.last_stderr"; assert_eq "cleanat-attested: index drift stderr" "0" "$?"
assert_eq "cleanat-attested: staged file survived" "staged-drift" "$(cat "$d/extra.txt")"

# Unknown tree sha: refused with a resolve message.
gs "$d" safe-reset --clean-at "$sha_base" "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
assert_eq "cleanat-attested: unknown tree refused (rc1)" "1" "$?"
gs "$d" safe-reset --clean-at "$sha_base" "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
grep -q 'cannot resolve expected tree' "$WORK/.last_stderr"; assert_eq "cleanat-attested: unknown tree stderr" "0" "$?"

# Arity: three args is a usage error.
gs "$d" safe-reset --clean-at "$sha_base" "$staged_tree3" extra
assert_eq "cleanat-attested: 3 args usage error (rc64)" "64" "$?"

# ============================================================================
# resolve-base (SPEC-025 M17 item 9, AC I)
# ============================================================================

d="$WORK/rb_none"; new_repo "$d"
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: no ref resolves -> rc1" "1" "$rc"
assert_eq "resolve-base: no ref resolves -> empty stdout" "" "$out"

gs "$WORK/rb_none" resolve-base extra-arg >/dev/null
assert_eq "resolve-base: extra argument -> usage 64" "64" "$?"

d="$WORK/rb_main_only"; mkdir -p "$d"
( cd "$d" && git init -b main -q && git symbolic-ref HEAD refs/heads/main ) >/dev/null 2>&1
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: order step 5 (local main, no master) -> rc0" "0" "$rc"
assert_eq "resolve-base: order step 5 (local main, no master) -> prints main" "main" "$out"

d="$WORK/rb_master_only"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
( cd "$d" && git branch -q main ) >/dev/null 2>&1
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: order step 4 (local master beats local main) -> rc0" "0" "$rc"
assert_eq "resolve-base: order step 4 (local master beats local main) -> prints master" "master" "$out"

d="$WORK/rb_origin_main"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
rb_bare="$WORK/rb_origin_main.git"; ( git init -b master -q --bare "$rb_bare" ) >/dev/null 2>&1
( cd "$d" && git remote add origin "$rb_bare" && git push -q origin master:main ) >/dev/null 2>&1
( cd "$d" && git fetch -q origin ) >/dev/null 2>&1
( cd "$d" && git branch -m master zzz-local ) >/dev/null 2>&1
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: order step 3 (origin/main, no origin/master, no local master) -> rc0" "0" "$rc"
assert_eq "resolve-base: order step 3 (origin/main, no origin/master, no local master) -> prints origin/main" "origin/main" "$out"

d="$WORK/rb_origin_master_beats_main"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
rb_bare2="$WORK/rb_origin_master.git"; ( git init -b master -q --bare "$rb_bare2" ) >/dev/null 2>&1
( cd "$d" && git remote add origin "$rb_bare2" && git push -q origin master && git push -q origin master:main ) >/dev/null 2>&1
( cd "$d" && git branch -m master zzz-local ) >/dev/null 2>&1
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: order step 2 (origin/master beats origin/main, no origin/HEAD, no local master) -> rc0" "0" "$rc"
assert_eq "resolve-base: order step 2 (origin/master beats origin/main, no origin/HEAD, no local master) -> prints origin/master" "origin/master" "$out"

d="$WORK/rb_origin_head"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
rb_bare3="$WORK/rb_origin_head.git"; ( git init -b master -q --bare "$rb_bare3" ) >/dev/null 2>&1
( cd "$d" && git remote add origin "$rb_bare3" && git push -q origin master && git remote set-head origin master ) >/dev/null 2>&1
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: order step 1 (origin/HEAD symbolic target wins over everything) -> rc0" "0" "$rc"
assert_eq "resolve-base: order step 1 (origin/HEAD symbolic target wins over everything) -> prints full refname" "refs/remotes/origin/master" "$out"

d="$WORK/rb_dangling_head"; new_repo "$d"
printf 'a\n' > "$d/a.txt"; commit_all "$d" "c1"
rb_bare4="$WORK/rb_dangling_head.git"; ( git init -b master -q --bare "$rb_bare4" ) >/dev/null 2>&1
( cd "$d" && git remote add origin "$rb_bare4" && git push -q origin master:main ) >/dev/null 2>&1
( cd "$d" && git branch -m master zzz-local ) >/dev/null 2>&1
# M1 repro (TL review): origin/HEAD -> origin/master (never pushed here;
# only origin/main exists). The pre-fix code printed this dangling target
# anyway (rc 0), leaving every downstream consumer unable to resolve it.
( cd "$d" && git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/master ) >/dev/null 2>&1
( cd "$d" && git rev-parse --verify --quiet refs/remotes/origin/master >/dev/null 2>&1 )
assert_eq "resolve-base (M1 fixture setup): origin/master must not resolve" "1" "$?"
out=$(gs "$d" resolve-base); rc=$?
assert_eq "resolve-base: dangling origin/HEAD target falls through to origin/main (M1) -> rc0" "0" "$rc"
assert_eq "resolve-base: dangling origin/HEAD target falls through to origin/main (M1) -> prints origin/main" "origin/main" "$out"

# ============================================================================
# premise (security council finding, Step 6c): `git merge --squash` refuses
# to overwrite an untracked, non-ignored file at a path the incoming branch
# adds. The end-state H/I untracked-safety design (T6) rests on this.
# ============================================================================

d="$WORK/squash_untracked_premise"; new_repo "$d"
printf 'base\n' > "$d/base.txt"; commit_all "$d" "base"
sha_before=$(rev "$d" HEAD)
( cd "$d" && git checkout -q -b feat ) >/dev/null 2>&1
printf 'added-by-branch\n' > "$d/newpath.txt"; commit_all "$d" "feat adds newpath.txt"
( cd "$d" && git checkout -q master ) >/dev/null 2>&1
printf 'unrelated-untracked-bytes\n' > "$d/newpath.txt"
( cd "$d" && git merge --squash feat ) >/dev/null 2>&1
squash_rc=$?
[ "$squash_rc" -ne 0 ] && pass "premise: squash refuses to overwrite untracked file at added path" || fail "premise: squash refuses to overwrite untracked file at added path" "rc=$squash_rc"
assert_eq "premise: untracked file bytes unchanged after refused squash" "unrelated-untracked-bytes" "$(cat "$d/newpath.txt" 2>/dev/null)"
assert_eq "premise: HEAD unchanged after refused squash" "$sha_before" "$(rev "$d" HEAD)"
gs "$d" is-clean --tracked-only
assert_eq "premise: tracked tree still clean after refused squash (no partial index change)" "0" "$?"
# ============================================================================
# static: no `git clean` anywhere in the library
# ============================================================================

grep_count=$(grep -c 'git clean' "$LIB" || true)
assert_eq "static: no 'git clean' in git-safety.sh" "0" "$grep_count"

FIXTURE_GITCLEAN="$WORK/planted-gitclean.sh"
printf '# a fixture line calling git clean -fd\n' > "$FIXTURE_GITCLEAN"
neg_count=$(grep -c 'git clean' "$FIXTURE_GITCLEAN" || true)
assert_eq "static negative control: planted 'git clean' detected" "1" "$neg_count"

# ============================================================================
# AC I: no copy of the base order list outside git-safety.sh
# ============================================================================

PRUNE_REMOTE="$HERE/../wrap-ticket/prune-remote.sh"
WORKTREE_LIB="$HERE/../worktree-lib.sh"
WRAP_SKILL="$HERE/../wrap-ticket/SKILL.md"

for f in "$PRUNE_REMOTE" "$WORKTREE_LIB" "$WRAP_SKILL"; do
  if [ -f "$f" ]; then
    order_count=$(grep -c 'origin/master origin/main master main' "$f" || true)
    assert_eq "AC I: no copy of the base order in $(basename "$f")" "0" "${order_count:-0}"
  else
    fail "AC I: no copy of the base order in $(basename "$f")" "file not found: $f"
  fi
done

FIXTURE_BASEORDER="$WORK/planted-baseorder.sh"
printf 'for ref in origin/master origin/main master main; do :; done\n' > "$FIXTURE_BASEORDER"
neg_count=$(grep -c 'origin/master origin/main master main' "$FIXTURE_BASEORDER" || true)
assert_eq "static negative control: planted base order detected" "1" "${neg_count:-0}"


printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
