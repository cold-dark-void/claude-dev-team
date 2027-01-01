#!/usr/bin/env bash
# SPEC-030 R22 + SPEC-069: static hygiene and fork-PR security gate for workflows.
#
# check_workflow FILE prints one "FAIL: <rule>: <detail>" line per violation:
#   G1 — top-level `permissions: contents: read`, no job-level permissions,
#        no `write` anywhere in the file.
#   G2 — every job under `jobs:` sets timeout-minutes (every all-tests-class
#        job = 30, never above 30; macos=45, rest=10).
#   G3 — every `uses:` line pins a full 40-hex SHA with a `# vX.Y.Z` comment.
#   B4 — the bump-class job has fetch-depth: 0, resolves its range through
#        resolve-event-range.sh, guards check-bump-class.sh --range with a
#        non-empty RANGE test, and never --commit HEAD.
#   B5 — the all-tests job has fetch-depth: 0 (suites read pinned base commits).
#   B6 — the fence-exec job runs `bash tools/fence-exec/run.sh` (CDT-272).
#   B7 — the spec-lint job runs `bash tools/spec-lint.sh` (CDT-273).
#   B8 — the macos job is a required gate: the CDT-844 event-guarded runs-on
#        expression (a macos-latest branch and a self-hosted label branch), no
#        continue-on-error, and `bash tools/run-all-tests.sh --portable
#        --platform macos` (CDT-502, SPEC-030 R32/R34).
#   B9 — the hook-templates job runs check-hook-templates.sh (CDT-502).
#   B10 — no job a pull_request run can reach selects a self-hosted runner:
#        only the macos job may name the self-hosted labels, and only behind
#        the pull_request guard ahead of them (CDT-844, SPEC-030 R34).
#   B11 — the shard set (CDT-894, SPEC-030 R14/R40): every all-tests-class job
#        (`all-tests` plus `all-tests-<n>`) is on ubuntu-latest, checks out
#        with fetch-depth: 0, declares no needs:, and runs `bash
#        tools/run-all-tests.sh --jobs 8 --shard K/N`; there are N >= 2 of them
#        sharing one N, and their K values are exactly 1..N.
#   B12 — pull_request/pull_request_target jobs cannot select self-hosted
#        runners without an event guard that selects a hosted runner.
#   B13 — pull_request_target cannot check out or fetch the PR head refs.
#   B14 — CDT-960 chief-e2e job shape, diff guard, failure artifact, and README
#        required-check entry.
#
# Bash + grep/awk only. Hermetic: no writes outside mktemp.
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd "$HERE/.." && pwd)

# shellcheck source=../tests/lib/hermetic.sh
. "$REPO_ROOT/tests/lib/hermetic.sh"
hermetic_init

FAIL_COUNT=0

# PR_GUARD — the pull-request arm of the CDT-844 guarded runs-on expression.
# B10 requires it to precede the self-hosted label list in the same value.
PR_GUARD="github.event_name == 'pull_request'"

# Single awk indent helper shared by runs_on_block and check_pr_head.
INDENT_AWK='function indent(s) { return match(s, /[^ \t]/) - 1 }'

# job_block FILE ID — prints the job block of job ID: the lines between its
# 2-space key and the next 2-space key (to end of file for the last job).
job_block() {
  awk -v id="  $2:" '
    $0 == id { on=1; next }
    on && /^  [A-Za-z0-9_-]+:$/ { exit }
    on { print }
  ' "$1"
}

workflow_job_ids() {
  awk '
    /^jobs:$/ { in_jobs=1; next }
    in_jobs && /^[^[:space:]]/ { in_jobs=0 }
    in_jobs && /^  [A-Za-z0-9_-]+:[[:space:]]*$/ {
      line=$0
      sub(/^  /, "", line)
      sub(/:[[:space:]]*$/, "", line)
      print line
    }
  ' "$1"
}

workflow_has_trigger() {
  awk -v event="$2" '
    /^on:[ \t]*/ {
      line=$0
      sub(/^on:[ \t]*/, "", line)
      sub(/^#.*/, "", line)
      sub(/[ \t]#.*/, "", line)
      if (line ~ "(^|[^A-Za-z0-9_])" event "([^A-Za-z0-9_]|$)") found=1
      if (line ~ /^[ \t]*$/) in_on=1
      next
    }
    in_on && /^[^ \t]/ { in_on=0 }
    in_on {
      line=$0
      gsub(/["\047]/, "", line)
      if (line ~ "^[ \t]*" event "[ \t]*:") found=1
    }
    END { exit !found }
  ' "$1"
}

runs_on_block() {
  job_block "$1" "$2" | awk "$INDENT_AWK"'
    /^[[:space:]]*runs-on:/ { base=indent($0); on=1; print; next }
    on && $0 !~ /^[ \t]*$/ && indent($0) <= base { on=0 }
    on { print }
  '
}

runs_on_guarded() { # runs_on_guarded RUNS_ON EVENT
  printf '%s\n' "$1" | awk -v event="$2" '
    { line=line $0 }
    END {
      gsub(/[[:space:]]/, "", line)
      gsub(/["\047]/, "", line)
      guard="github.event_name==" event
      g=index(line, guard)
      if (!g) exit 1
      after=substr(line, g + length(guard), 1)
      if (after ~ /[A-Za-z0-9_]/) exit 1
      s=index(line, "self-hosted")
      if (!s || s <= g) exit 1
      before=substr(line, g + length(guard), s - g - length(guard))
      and_pos=0; pos=1
      while ((p=index(substr(before, pos), "&&")) > 0) {
        and_pos=pos + p - 1
        pos=and_pos + 2
      }
      if (and_pos > 0 && substr(before, and_pos + 2) ~ /(macos-latest|ubuntu-latest|windows-latest|linux|macos|windows)/) found=1
      exit !found
    }
  '
}

check_self_hosted() {
  local file="$1" triggers="" event id ro
  if workflow_has_trigger "$file" pull_request; then triggers="$triggers pull_request"; fi
  if workflow_has_trigger "$file" pull_request_target; then triggers="$triggers pull_request_target"; fi
  [ -n "$triggers" ] || return 0
  id=""
  while IFS= read -r id || [ -n "$id" ]; do
    [ -n "$id" ] || continue
    ro=$(runs_on_block "$file" "$id")
    case "$ro" in
      *self-hosted*) ;;
      *) continue ;;
    esac
    for event in $triggers; do
      if ! runs_on_guarded "$ro" "$event"; then
        echo "FAIL: B12: job '$id' selects a self-hosted runner for $event without an event guard"
      fi
    done
  done < <(workflow_job_ids "$file")
}

check_pr_head() {
  local file="$1"
  workflow_has_trigger "$file" pull_request_target || return 0
  awk "$INDENT_AWK"'
    function flush(   checkout, run, head) {
      if (!in_step) return
      checkout=index(step, "actions/checkout") > 0 && index(step, "uses:") > 0
      run=index(step, "run:") > 0
      head=index(step, "github.event.pull_request.head.") || index(step, "github.head_ref") || index(step, "refs/pull/")
      if (checkout && step ~ /refs?:[ \t]*/ && head) printf "FAIL: B13: pull_request_target PR-head checkout at line %d\n", step_line
      if (run && index(step, "refs/pull/")) printf "FAIL: B13: pull_request_target run fetches refs/pull/ at line %d\n", step_line
      in_step=0
    }
    /^[ \t]*steps:[ \t]*$/ { in_steps=1; step_indent=-1; next }
    in_steps && /^[ \t]*-[ \t]*/ {
      ind=indent($0)
      if (step_indent < 0 || ind <= step_indent) {
        flush()
        in_step=1; step=$0 "\n"; step_line=NR; step_indent=ind
        next
      }
    }
    in_steps && in_step {
      ind=indent($0)
      if (ind <= step_indent && $0 !~ /^[ \t]*$/) { flush(); in_steps=0; next }
      step=step $0 "\n"
      next
    }
    END { flush() }
  ' "$file"
}

check_action_pins() {
  local file="$1"
  local local_re="^[[:space:]]*(-[[:space:]]*)?uses:[[:space:]]*[\"']?\\./"
  # Preserve G3's pre-existing lowercase-only 40-hex rule shape.
  local pin_re="^[[:space:]]*(-[[:space:]]*)?uses:[[:space:]]*[\"']?[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*@[0-9a-f]{40}[\"']?[[:space:]]+# v[0-9]+\\.[0-9]+\\.[0-9]+[[:space:]]*$"
  local line="" lineno="" rest=""
  grep -nE '^[[:space:]]*(-[[:space:]]*)?uses:[[:space:]]*' "$file" | while IFS= read -r line || [ -n "$line" ]; do
    lineno=${line%%:*}
    rest=${line#*:}
    if printf '%s\n' "$rest" | grep -qE "$local_re"; then continue; fi
    if ! printf '%s\n' "$rest" | grep -qE "$pin_re"; then
      echo "FAIL: G3: unpinned or malformed uses: at line $lineno: $rest"
    fi
  done
}

check_workflow_security() {
  local file="$1"
  check_action_pins "$file"
  check_self_hosted "$file"
  check_pr_head "$file"
}

# check_workflow FILE — prints FAIL lines for every violation found in FILE.
check_workflow() {
  local file="$1"
  local -a job_ids=()

  # --- G1: top-level permissions: contents: read; no job-level permissions;
  #     no "write" anywhere. ---
  if ! awk '
    /^permissions:$/ { p=1; next }
    p && /^[a-z]/ { p=0 }
    p && /^[[:space:]]+contents:[[:space:]]*read[[:space:]]*$/ { found=1 }
    END { exit !found }
  ' "$file"; then
    echo "FAIL: G1: no top-level permissions: contents: read block"
  fi

  if grep -nE '^[[:space:]]{4}permissions:' "$file" >/dev/null; then
    grep -nE '^[[:space:]]{4}permissions:' "$file" | while IFS=: read -r lineno _; do
      echo "FAIL: G1: job-level permissions: block at line $lineno"
    done
  fi

  if grep -niE 'write' "$file" >/dev/null; then
    grep -niE 'write' "$file" | while IFS=: read -r lineno rest; do
      echo "FAIL: G1: 'write' found at line $lineno: $rest"
    done
  fi

  # --- job ids, in file order, under jobs: ---
  while IFS= read -r id; do
    job_ids+=("$id")
  done < <(workflow_job_ids "$file")

  # --- G2: every job has timeout-minutes; all-tests=30, macos=45, others=10. ---
  local i
  for ((i = 0; i < ${#job_ids[@]}; i++)); do
    local id="${job_ids[$i]}"
    local next_id="${job_ids[$((i + 1))]:-}"
    local block
    if [ -n "$next_id" ]; then
      block=$(awk -v id="  $id:" -v nid="  $next_id:" '
        $0 == id { on=1; next }
        on && $0 == nid { exit }
        on { print }
      ' "$file")
    else
      block=$(awk -v id="  $id:" '
        $0 == id { on=1; next }
        on { print }
      ' "$file")
    fi
    local tm
    tm=$(printf '%s\n' "$block" | grep -oE 'timeout-minutes:[[:space:]]*[0-9]+' | head -1 | grep -oE '[0-9]+$')
    if [ -z "$tm" ]; then
      echo "FAIL: G2: job '$id' has no timeout-minutes"
      continue
    fi
    case "$id" in
      # CDT-894 (R22): every all-tests-class job — `all-tests` and its
      # `all-tests-<n>` shards — gates at 30; a shard above 30 is a FAIL.
      all-tests | all-tests-[0-9] | all-tests-[0-9][0-9]) want=30 ;;
      macos) want=45 ;;
      *) want=10 ;;
    esac
    if [ "$tm" != "$want" ]; then
      echo "FAIL: G2: job '$id' timeout-minutes is $tm, want $want"
    fi
  done

  # --- G3 and the generic workflow security checks. ---
  check_workflow_security "$file"

  # --- B4: bump-class job has fetch-depth: 0, resolver + guarded --range,
  #     and no --commit HEAD. ---
  local bc_block
  bc_block=$(awk '
    /^  bump-class:$/ { on=1; next }
    on && /^  [A-Za-z0-9_-]+:$/ { exit }
    on { print }
  ' "$file")
  if [ -z "$bc_block" ]; then
    echo "FAIL: B4: no bump-class job found"
  else
    if ! printf '%s\n' "$bc_block" | grep -qE 'fetch-depth:[[:space:]]*0[[:space:]]*$'; then
      echo "FAIL: B4: bump-class job missing fetch-depth: 0"
    fi
    if ! printf '%s\n' "$bc_block" | grep -qE 'check-bump-class.sh.*--range'; then
      echo "FAIL: B4: bump-class job missing check-bump-class.sh --range"
    fi
    if ! printf '%s\n' "$bc_block" | grep -qF 'RANGE=$(bash skills/release/resolve-event-range.sh)'; then
      echo "FAIL: B4: bump-class job missing resolve-event-range.sh"
    fi
    if printf '%s\n' "$bc_block" | grep -qF 'RANGE="$PUSH_BEFORE..$PUSH_AFTER"'; then
      echo "FAIL: B4: bump-class job builds an inline event-SHA range"
    fi
    if ! printf '%s\n' "$bc_block" | awk '
      {
        line=$0
        sub(/^[[:space:]]+/, "", line)
        if (line == "if [ -n \"$RANGE\" ]; then") { guard=1; next }
        if (guard && line == "bash skills/release/check-bump-class.sh --range \"$RANGE\"") { call=1; next }
        if (guard && call && line == "fi") { found=1 }
      }
      END { exit !found }
    '; then
      echo "FAIL: B4: check-bump-class.sh --range is not guarded by non-empty RANGE"
    fi
    if printf '%s\n' "$bc_block" | grep -qE -- '--commit[[:space:]]+HEAD'; then
      echo "FAIL: B4: bump-class job still uses --commit HEAD"
    fi
  fi

  # --- B5: all-tests job has fetch-depth: 0 (suites read pinned base commits)
  # --- and runs the pool, sharded (CDT-534 + CDT-894, SPEC-030 R14/R15/R40). ---
  local at_block
  at_block=$(awk '
    /^  all-tests:$/ { on=1; next }
    on && /^  [A-Za-z0-9_-]+:$/ { exit }
    on { print }
  ' "$file")
  if [ -z "$at_block" ]; then
    echo "FAIL: B5: no all-tests job found"
  elif ! printf '%s\n' "$at_block" | grep -qE 'fetch-depth:[[:space:]]*0([[:space:]]|$)'; then
    echo "FAIL: B5: all-tests job missing fetch-depth: 0"
  elif ! printf '%s\n' "$at_block" | grep -qE 'run:[[:space:]]*bash tools/run-all-tests\.sh --jobs 8 --shard [0-9]+/[0-9]+[[:space:]]*$'; then
    echo "FAIL: B5: all-tests job does not run bash tools/run-all-tests.sh --jobs 8 --shard K/N"
  fi

  # --- B6: the fence-exec job runs the harness (CDT-272). ---
  local fe_block
  fe_block=$(awk '
    /^  fence-exec:$/ { on=1; next }
    on && /^  [A-Za-z0-9_-]+:$/ { exit }
    on { print }
  ' "$file")
  if [ -z "$fe_block" ]; then
    echo "FAIL: B6: no fence-exec job found"
  elif ! printf '%s\n' "$fe_block" | grep -qE 'run:[[:space:]]*bash tools/fence-exec/run\.sh[[:space:]]*$'; then
    echo "FAIL: B6: fence-exec job does not run bash tools/fence-exec/run.sh"
  fi

  # --- B7: the spec-lint job runs the spec gate (CDT-273). ---
  local sl_block
  sl_block=$(awk '
    /^  spec-lint:$/ { on=1; next }
    on && /^  [A-Za-z0-9_-]+:$/ { exit }
    on { print }
  ' "$file")
  if [ -z "$sl_block" ]; then
    echo "FAIL: B7: no spec-lint job found"
  elif ! printf '%s\n' "$sl_block" | grep -qE 'run:[[:space:]]*bash tools/spec-lint\.sh[[:space:]]*$'; then
    echo "FAIL: B7: spec-lint job does not run bash tools/spec-lint.sh"
  fi

  # --- B8: required macOS gate (CDT-502, SPEC-030 R32/R34). CDT-844 re-keys
  #     the runner check onto the event-guarded runs-on expression: it must
  #     carry the hosted branch (macos-latest) and the self-hosted label
  #     branch. The pull_request guard ahead of the labels is rule B10. ---
  local mac_block
  mac_block=$(job_block "$file" macos)
  if [ -z "$mac_block" ]; then
    echo "FAIL: B8: no macos job found"
  elif ! printf '%s\n' "$mac_block" | grep -qE '^[[:space:]]*runs-on:[[:space:]]*\$\{\{.*macos-latest'; then
    echo "FAIL: B8: macos job runs-on is not an expression with a macos-latest branch"
  elif ! printf '%s\n' "$mac_block" | grep -qE 'fromJSON\(.\[.self-hosted'; then
    echo "FAIL: B8: macos job runs-on has no self-hosted label branch (R32: the lane runs on the Mac mini)"
  elif printf '%s\n' "$mac_block" | grep -qE '^[[:space:]]*continue-on-error:'; then
    echo "FAIL: B8: macos job is continue-on-error (required gate per CDT-502)"
  elif ! printf '%s\n' "$mac_block" | grep -qE 'run:[[:space:]]*bash tools/run-all-tests\.sh --portable --platform macos[[:space:]]*$'; then
    echo "FAIL: B8: macos job does not run bash tools/run-all-tests.sh --portable --platform macos"
  elif printf '%s\n' "$mac_block" | grep -qE -- '--jobs'; then
    echo "FAIL: B8: macos job must not pass --jobs (R32; default jobs=1)"
  elif ! printf '%s\n' "$mac_block" | grep -qE 'fetch-depth:[[:space:]]*0([[:space:]]|$)'; then
    echo "FAIL: B8: macos job missing fetch-depth: 0 (R22: the lane runs suites that read pinned base commits)"
  fi

  # --- B9: the hook-templates job runs the template gate (CDT-502). ---
  local ht_block
  ht_block=$(awk '
    /^  hook-templates:$/ { on=1; next }
    on && /^  [A-Za-z0-9_-]+:$/ { exit }
    on { print }
  ' "$file")
  if [ -z "$ht_block" ]; then
    echo "FAIL: B9: no hook-templates job found"
  elif ! printf '%s\n' "$ht_block" | grep -qE 'run:[[:space:]]*bash skills/init-orchestration/check-hook-templates\.sh[[:space:]]*$'; then
    echo "FAIL: B9: hook-templates job does not run bash skills/init-orchestration/check-hook-templates.sh"
  fi

  # --- B10: no job a pull_request run can reach selects a self-hosted runner
  #     (CDT-844, SPEC-030 R34). Only the macos job may name the self-hosted
  #     labels, and only behind the pull_request guard that precedes them in
  #     the same runs-on value. ---
  for ((i = 0; i < ${#job_ids[@]}; i++)); do
    local b10_id="${job_ids[$i]}"
    local ro
    ro=$(job_block "$file" "$b10_id" | grep -E '^[[:space:]]*runs-on:' | head -1)
    case "$ro" in
      *self-hosted*) ;;
      *) continue ;;
    esac
    if [ "$b10_id" != macos ]; then
      echo "FAIL: B10: job '$b10_id' selects a self-hosted runner a pull_request run can reach"
      continue
    fi
    local guarded
    guarded=$(printf '%s\n' "$ro" | awk -v guard="$PR_GUARD" '
      { g = index($0, guard); s = index($0, "self-hosted") }
      END { exit !(g > 0 && s > 0 && g < s) }
    ' && echo ok)
    if [ -z "$guarded" ]; then
      echo "FAIL: B10: macos job selects self-hosted with no $PR_GUARD ahead of the label list"
    fi
  done

  # --- B11: the shard set (CDT-894, SPEC-030 R14/R40). Every all-tests-class
  #     job (`all-tests` plus `all-tests-<n>`) runs its own slice of the
  #     discovery list: ubuntu-latest, fetch-depth: 0, no `needs:`, and the
  #     step `bash tools/run-all-tests.sh --jobs 8 --shard K/N`. The K values
  #     across the workflow MUST be exactly 1..N for ONE N — no gap, no
  #     duplicate — so every suite runs in exactly one shard, and N >= 2. ---
  local b11_id b11_block b11_shard b11_k b11_n b11_dup b11_count=0
  local b11_ks="" b11_ns=""
  for ((i = 0; i < ${#job_ids[@]}; i++)); do
    b11_id="${job_ids[$i]}"
    case "$b11_id" in
      all-tests | all-tests-[0-9] | all-tests-[0-9][0-9]) ;;
      *) continue ;;
    esac
    b11_block=$(job_block "$file" "$b11_id")
    if ! printf '%s\n' "$b11_block" | grep -qE '^[[:space:]]*runs-on:[[:space:]]*ubuntu-latest[[:space:]]*$'; then
      echo "FAIL: B11: job '$b11_id' is not on ubuntu-latest"
    fi
    if ! printf '%s\n' "$b11_block" | grep -qE 'fetch-depth:[[:space:]]*0([[:space:]]|$)'; then
      echo "FAIL: B11: job '$b11_id' missing fetch-depth: 0 (shard suites read pinned base commits)"
    fi
    if printf '%s\n' "$b11_block" | grep -qE '^[[:space:]]*needs:'; then
      echo "FAIL: B11: job '$b11_id' declares needs: (the shards MUST run in parallel)"
    fi
    b11_shard=$(printf '%s\n' "$b11_block" \
      | grep -oE 'run:[[:space:]]*bash tools/run-all-tests\.sh --jobs 8 --shard [0-9]+/[0-9]+[[:space:]]*$' \
      | head -1 | grep -oE '[0-9]+/[0-9]+$')
    if [ -z "$b11_shard" ]; then
      echo "FAIL: B11: job '$b11_id' does not run bash tools/run-all-tests.sh --jobs 8 --shard K/N"
      continue
    fi
    b11_ks="$b11_ks ${b11_shard%%/*}"
    b11_ns="$b11_ns ${b11_shard##*/}"
    b11_count=$((b11_count + 1))
  done

  if [ "$b11_count" -eq 0 ]; then
    echo "FAIL: B11: no all-tests-class job found"
  elif [ "$b11_count" -lt 2 ]; then
    echo "FAIL: B11: $b11_count sharded all-tests-class job(s); R14 needs N >= 2 parallel shards"
  else
    if [ "$(printf '%s\n' $b11_ns | LC_ALL=C sort -u | wc -l | tr -d ' ')" -ne 1 ]; then
      echo "FAIL: B11: the shards disagree on N: $(printf '%s\n' $b11_ns | LC_ALL=C sort -u | tr '\n' ' ')"
    fi
    b11_n=$(printf '%s\n' $b11_ns | LC_ALL=C sort -u | head -1)
    b11_dup=$(printf '%s\n' $b11_ks | LC_ALL=C sort | uniq -d | tr '\n' ' ')
    if [ -n "$b11_dup" ]; then
      echo "FAIL: B11: duplicate shard index/indices: $b11_dup (need exactly 1..$b11_n)"
    fi
    for ((b11_k = 1; b11_k <= b11_n; b11_k++)); do
      if ! printf '%s\n' $b11_ks | grep -qx "$b11_k"; then
        echo "FAIL: B11: no shard job carries --shard $b11_k/$b11_n (indices present: $b11_ks )"
      fi
    done
  fi
}

check_chief_e2e() { # check_chief_e2e FILE — CDT-960 AC6 job and docs shape.
  local file="$1" block
  block=$(job_block "$file" chief-e2e)
  if [ -z "$block" ]; then
    echo "FAIL: B14: no chief-e2e job found"
  else
    if ! printf '%s\n' "$block" | grep -qE '^[[:space:]]*runs-on:[[:space:]]*ubuntu-latest[[:space:]]*$'; then
      echo "FAIL: B14: chief-e2e is not on ubuntu-latest"
    fi
    if ! printf '%s\n' "$block" | grep -qF 'git diff --quiet "$RANGE" -- control-plane/cmd/chiefd/'; then
      echo "FAIL: B14: chief-e2e lacks the control-plane/cmd/chiefd diff guard"
    fi
    if ! printf '%s\n' "$block" | grep -qF 'test-chief-e2e.sh'; then
      echo "FAIL: B14: chief-e2e does not run the served-page suite"
    fi
    if ! printf '%s\n' "$block" | grep -qF 'actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02 # v4.6.2'; then
      echo "FAIL: B14: chief-e2e failure upload is not the exact v4.6.2 pin"
    fi
    if ! printf '%s\n' "$block" | grep -qF 'if: failure()'; then
      echo "FAIL: B14: chief-e2e failure upload is not failure-gated"
    fi
    if ! printf '%s\n' "$block" | grep -qF 'CHIEF_E2E_ARTIFACT_DIR'; then
      echo "FAIL: B14: chief-e2e does not retain temporary failure artifacts"
    fi
    if ! printf '%s\n' "$block" | grep -qF 'actions/setup-node@39370e3970a6d050c480ffad4ff0ed4d3fdee5af # v4.1.0'; then
      echo "FAIL: B14: chief-e2e lacks the SHA-pinned Node setup"
    fi
    if ! printf '%s\n' "$block" | grep -qF "node-version: '22'"; then
      echo "FAIL: B14: chief-e2e does not select Node 22 for global WebSocket"
    fi
  fi
  if ! grep -qF 'The `macos` and `chief-e2e` jobs are required gates.' "$REPO_ROOT/README.md"; then
    echo "FAIL: B14: README CI required-checks entry lacks chief-e2e"
  fi
}

run_check() { # run_check LABEL FILE [CHECKER] — runs a check and counts FAILs.
  local label="$1" file="$2" checker="${3:-check_workflow}"
  local out rc
  out=$("$checker" "$file" 2>&1)
  rc=$?
  if [ -n "$out" ] || [ "$rc" -ne 0 ]; then
    if [ -n "$out" ]; then
      printf '%s\n' "$out" | while IFS= read -r line || [ -n "$line" ]; do
        echo "$label: $line"
      done
    fi
    local n
    n=$(printf '%s\n' "$out" | grep -c '^FAIL:' || true)
    if [ "$n" -eq 0 ]; then n=1; fi
    FAIL_COUNT=$((FAIL_COUNT + n))
    return 1
  fi
  return 0
}

LIVE="$REPO_ROOT/.github/workflows/smoke.yml"
[ -f "$LIVE" ] || { echo "FAIL: live smoke.yml missing"; FAIL_COUNT=$((FAIL_COUNT+1)); }

# --- Live checks: smoke keeps its legacy rules; every workflow gets the
#     generic security checks. ---
workflow_count=0
for file in "$REPO_ROOT"/.github/workflows/*.yml "$REPO_ROOT"/.github/workflows/*.yaml; do
  [ -f "$file" ] || continue
  workflow_count=$((workflow_count+1))
  rel=${file#"$REPO_ROOT/"}
  if [ "$file" = "$LIVE" ]; then
    if run_check "live" "$file"; then
      echo "OK: live smoke.yml has no G1/G2/G3/B4/B5/B6/B7/B8/B9/B10/B11 violations"
    else
      echo "FAIL: live smoke.yml has violations (see above)"
    fi
  elif run_check "live:$rel" "$file" check_workflow_security; then
    echo "OK: live $rel has no generic security violations"
  else
    echo "FAIL: live $rel has generic security violations (see above)"
  fi
done
if [ -f "$LIVE" ]; then
  run_check "live:chief-e2e" "$LIVE" check_chief_e2e || true
fi
if [ "$workflow_count" -eq 0 ]; then
  echo "FAIL: no workflow files found"
  FAIL_COUNT=$((FAIL_COUNT+1))
fi

# --- Bite tests: each mutation must produce >=1 FAIL naming its rule. ---
WORK="$HERMETIC_ROOT/work"
mkdir -p "$WORK"

bite_result() { # bite_result LABEL EXPECT_RULE FILE
  local label="$1" expect_rule="$2" f="$3"
  local out
  out=$("${BITE_CHECKER:-check_workflow}" "$f")
  if printf '%s\n' "$out" | grep -q "FAIL: $expect_rule:"; then
    echo "OK: bite $label triggers $expect_rule"
  else
    echo "FAIL: bite-harness: $label did not trigger $expect_rule"
    FAIL_COUNT=$((FAIL_COUNT + 1))
  fi
}

bite() { # bite LABEL SED_SCRIPT EXPECT_RULE
  local label="$1" sed_script="$2" expect_rule="$3"
  local f="$WORK/$label.yml"
  sed -E "$sed_script" "$LIVE" > "$f" || return 1
  BITE_CHECKER=check_workflow bite_result "$label" "$expect_rule" "$f"
}

# Drop the top-level permissions block.
bite "no-permissions" '/^permissions:$/,/^$/d' "G1"

# Drop one timeout-minutes line (the first job's). POSIX `1,/re/` — the GNU
# `0,/re/` first-match address is rejected by BSD sed (CDT-502-C4 AC4).
bite "no-timeout" '1,/timeout-minutes:/{/timeout-minutes:/d;}' "G2"

# CDT-843 — Macos timeout regressions 45→10 and 45→30 must FAIL G2.
# The lane previously ran 20m21s and was canceled at the old 20 ceiling.
# POSIX form: the macos-block range negate-branches non-range lines, matching the
# all-tests-shallow shape (identical on GNU and BSD sed).
bite "macos-timeout-10" '/^  macos:$/,/^$/!b
s/timeout-minutes: 45/timeout-minutes: 10/' "G2"
bite "macos-timeout-30" '/^  macos:$/,/^$/!b
s/timeout-minutes: 45/timeout-minutes: 30/' "G2"

# All-tests timeout regression 30→20 must FAIL G2 (the suite set runs past 20).
# Same POSIX block-range shape as macos-timeout-10 (identical on GNU/BSD sed).
bite "all-tests-timeout-20" '/^  all-tests:$/,/^$/!b
s/timeout-minutes: 30/timeout-minutes: 20/' "G2"

# Revert one checkout to a moving major tag.
bite "moving-tag" 's/actions\/checkout@[0-9a-f]{40} # v[0-9.]+/actions\/checkout@v4/' "G3"

# SHA pin present but missing the version comment.
bite "no-comment" 's/(actions\/checkout@[0-9a-f]{40}) # v[0-9.]+/\1/' "G3"

# Restore --commit HEAD in the bump-class job.
bite "commit-head" 's/check-bump-class\.sh --range "\$RANGE"/check-bump-class.sh --commit HEAD/' "B4"

# Build the event range inline instead of using the resolver.
bite "bump-inline-range" 's#RANGE=\$\(bash skills/release/resolve-event-range\.sh\)#RANGE="$PUSH_BEFORE..$PUSH_AFTER"#' "B4"

# Delete the non-empty-range guard around check-bump-class.sh.
bite "bump-no-empty-guard" '/^[[:space:]]*if \[ -n "\$RANGE" \]; then$/d' "B4"

# Drop fetch-depth from the all-tests job (shallow clone breaks pinned-commit reads).
# POSIX form: a top-level negated `anchor,$!b` keeps pre-anchor fetch-depth
# lines, identical on GNU and BSD sed (CDT-502-C4 AC4).
bite "all-tests-shallow" '/^  all-tests:$/,$!b
/fetch-depth:/d' "B5"

# Drop the fence-exec job (the harness would stop running in CI).
bite "no-fence-exec" '/^  fence-exec:$/,/^$/d' "B6"

# Point the fence-exec job at another command.
bite "fence-exec-wrong-command" 's#bash tools/fence-exec/run\.sh#bash tools/smoke/run.sh#' "B6"

# Drop the spec-lint job.
bite "no-spec-lint" '/^  spec-lint:$/,/^$/d' "B7"

# Point the spec-lint job at another command.
bite "spec-lint-wrong-command" 's#bash tools/spec-lint\.sh#bash tools/smoke/run.sh#' "B7"

# Drop the macos job.
bite "no-macos" '/^  macos:$/,/^$/d' "B8"

# Drop fetch-depth from the macos job only (all-tests keeps its own).
# A shallow macOS clone has no pinned base commits, so the receipts suite
# fails AC7/AC8/AC9 on that lane (SPEC-030 R22).
bite "macos-shallow" '/^  macos:$/,/^  hook-templates:$/!b
/fetch-depth:/d' "B8"

# Restore the informational skip: continue-on-error present must FAIL B8.
# Anchored on the guarded runs-on line (CDT-844): the line is unique in the file.
bite "macos-continue-on-error" 's#^    runs-on: \$\{\{#&\
    continue-on-error: true#' "B8"

# Point the macOS lane at an ubuntu runner.
bite "macos-runner" 's#^    runs-on: \$\{\{.*#    runs-on: ubuntu-latest#' "B8"

# Run the suite without --portable --platform macos.
bite "macos-full" 's#bash tools/run-all-tests\.sh --portable#bash tools/run-all-tests.sh#' "B8"

# Drop the hook-templates job (the gate would stop running in CI).
bite "no-hook-templates" '/^  hook-templates:$/,/^$/d' "B9"

# Point the hook-templates job at another command.
bite "hook-templates-wrong-command" 's#bash skills/init-orchestration/check-hook-templates\.sh#bash tools/smoke/run.sh#' "B9"

# CDT-844 — the self-hosted labels with no event guard: a pull_request run would
# queue for the Mac mini, and a fork PR could reach it.
bite "macos-self-hosted-unconditional" 's#^    runs-on: \$\{\{.*#    runs-on: ["self-hosted", "macOS", "cdtci"]#' "B10"

# CDT-844 — the guard deleted from the guarded runs-on expression. The `.` arms
# match the quote characters, so the script needs no nested quoting; `\|` keeps
# the alternation operator literal.
bite "macos-pr-guard-gone" 's/github.event_name == .pull_request. \|\| //' "B10"

# CDT-844 — a self-hosted label on a job that is not the macOS lane.
# POSIX block-range shape (GNU/BSD sed), as in the macos-shallow bite.
bite "smoke-self-hosted" '/^  smoke:$/,/^  skill-lint:$/!b
s/runs-on: ubuntu-latest/runs-on: ["self-hosted", "Linux"]/' "B10"

# CDT-894 (R22) — a shard job above the 30-minute cap. Same POSIX block-range
# shape as all-tests-timeout-20.
bite "shard-timeout-31" '/^  all-tests-2:$/,/^$/!b
s/timeout-minutes: 30/timeout-minutes: 31/' "G2"

# CDT-894 (R14) — a shard job on a shallow clone: the pinned-commit suites in
# its slice go red. Bounded by the next shard job's key so only all-tests-2 is
# touched (macos keeps its own fetch-depth).
bite "shard-shallow" '/^  all-tests-2:$/,/^  all-tests-3:$/!b
/fetch-depth:/d' "B11"

# CDT-894 (R14) — a shard job that runs the whole suite set (no --shard): every
# suite runs N times and the 15-minute budget is gone.
bite "shard-no-selector" 's#bash tools/run-all-tests\.sh --jobs 8 --shard 2/3#bash tools/run-all-tests.sh --jobs 8#' "B11"

# CDT-894 (R14) — two jobs on shard 2, none on shard 3: shard 3's suites never
# run, so the union of the shards is no longer the discovery list.
bite "shard-dup-index" 's#--shard 3/3#--shard 2/3#' "B11"

# CDT-894 (R14) — the mirrored bite: two jobs on shard 3, a missing index 2.
bite "shard-missing-index" 's#--shard 2/3#--shard 3/3#' "B11"

# CDT-894 (R14) — the shard set collapses to one job (N = 1): no parallelism,
# the job is back over its budget.
bite "shard-single-job" '/^  all-tests-2:$/,/^$/d
/^  all-tests-3:$/,/^$/d' "B11"

# CDT-894 (R14) — a shard chained behind the all-tests job with needs: the
# shards run in series, not in parallel.
bite "shard-needs" 's#^  all-tests-2:$#&\
    needs: all-tests#' "B11"

# CDT-954: small security fixtures use only the generic checks, not the
# smoke-specific G1/G2/B4-B11 contract.
bite_content() { # bite_content LABEL EXPECT_RULE — read workflow YAML on stdin
  local label="$1" expect_rule="$2"
  local f="$WORK/$label.yml"
  cat > "$f" || return 1
  BITE_CHECKER=check_workflow_security bite_result "$label" "$expect_rule" "$f"
}

bite_content "pr-self-hosted-unguarded" "B12" <<'EOF'
name: fixture
on: pull_request
jobs:
  test:
    runs-on: [self-hosted, cdtci]
    steps:
      - run: echo test
EOF

bite_content "pr-target-self-hosted-unguarded" "B12" <<'EOF'
name: fixture
on: pull_request_target
jobs:
  test:
    runs-on: [self-hosted, cdtci]
    steps:
      - run: echo test
EOF

bite_content "pr-target-head-checkout" "B13" <<'EOF'
name: fixture
on: pull_request_target
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262 # v4.4.0
        with:
          ref: ${{ github.event.pull_request.head.sha }}
EOF

bite_content "pr-target-head-ref-checkout" "B13" <<'EOF'
name: fixture
on: pull_request_target
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262 # v4.4.0
        with:
          ref: ${{ github.head_ref }}
EOF

bite_content "pr-target-pull-ref-run" "B13" <<'EOF'
name: fixture
on: pull_request_target
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: git fetch origin refs/pull/123/merge
EOF

bite_content "uppercase-sha" "G3" <<'EOF'
name: fixture
on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@11D5960A326750D5838078E36CF38B85AF677262 # v4.4.0
EOF

bite_content "unpinned-remote-action" "G3" <<'EOF'
name: fixture
on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: some/action@v1
EOF

# CDT-960 AC6 mutation checks use the dedicated job/docs checker.
f="$WORK/chief-e2e-no-guard.yml"
sed -E 's/git diff --quiet/git diff --name-only/' "$LIVE" > "$f"
BITE_CHECKER=check_chief_e2e bite_result "chief-e2e-no-guard" "B14" "$f"
f="$WORK/chief-e2e-moving-artifact.yml"
sed -E 's|actions/upload-artifact@[0-9a-f]{40} # v[0-9.]+|actions/upload-artifact@v4|' "$LIVE" > "$f"
BITE_CHECKER=check_chief_e2e bite_result "chief-e2e-moving-artifact" "B14" "$f"
f="$WORK/chief-e2e-wrong-artifact-pin.yml"
sed -E 's|actions/upload-artifact@[0-9a-f]{40} # v4\.6\.2|actions/upload-artifact@0000000000000000000000000000000000000000 # v4.6.2|' "$LIVE" > "$f"
BITE_CHECKER=check_chief_e2e bite_result "chief-e2e-wrong-artifact-pin" "B14" "$f"
f="$WORK/chief-e2e-no-node.yml"
sed -E '/actions\/setup-node@/d' "$LIVE" > "$f"
BITE_CHECKER=check_chief_e2e bite_result "chief-e2e-no-node" "B14" "$f"
f="$WORK/chief-e2e-node-20.yml"
sed -E "s/node-version: '22'/node-version: '20'/" "$LIVE" > "$f"
BITE_CHECKER=check_chief_e2e bite_result "chief-e2e-node-20" "B14" "$f"

if [ "$FAIL_COUNT" -eq 0 ]; then
  echo "PASS: ci-workflow-test"
  exit 0
else
  echo "FAIL: ci-workflow-test ($FAIL_COUNT failure(s))"
  exit 1
fi
