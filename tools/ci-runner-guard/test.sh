#!/usr/bin/env bash
# SPEC-069 AC4: stubbed-environment proof for the job-started guard.
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
GUARD="$HERE/job-started.sh"
PASS=0
FAIL=0

run_guard() { # run_guard EVENT_SET EVENT REF_SET REF
  local event_set="$1" event="$2" ref_set="$3" ref="$4"
  if [ "$event_set" = 1 ] && [ "$ref_set" = 1 ]; then
    OUT=$(env -i PATH="$PATH" GITHUB_EVENT_NAME="$event" GITHUB_REF="$ref" bash "$GUARD" 2>&1)
  elif [ "$event_set" = 1 ]; then
    OUT=$(env -i PATH="$PATH" GITHUB_EVENT_NAME="$event" bash "$GUARD" 2>&1)
  elif [ "$ref_set" = 1 ]; then
    OUT=$(env -i PATH="$PATH" GITHUB_REF="$ref" bash "$GUARD" 2>&1)
  else
    OUT=$(env -i PATH="$PATH" bash "$GUARD" 2>&1)
  fi
  RC=$?
}

expect_refused() { # expect_refused LABEL
  if [ "$RC" -ne 0 ]; then
    PASS=$((PASS + 1))
  else
    FAIL=$((FAIL + 1))
    echo "FAIL: $1: guard allowed a job that must be refused"
  fi
}

expect_allowed() { # expect_allowed LABEL
  if [ "$RC" -eq 0 ]; then
    PASS=$((PASS + 1))
  else
    FAIL=$((FAIL + 1))
    echo "FAIL: $1: guard refused an allowed job (rc=$RC): $OUT"
  fi
}

run_guard 1 pull_request 1 refs/heads/master
expect_refused "fake pull_request"
run_guard 1 pull_request_target 1 refs/heads/master
expect_refused "fake pull_request_target"
run_guard 1 push 1 refs/heads/master
expect_allowed "push to master"
run_guard 1 workflow_dispatch 1 refs/heads/master
expect_allowed "dispatch to master"
run_guard 1 push 1 refs/heads/feature
expect_refused "non-master branch"
run_guard 1 push 1 refs/tags/v1.2.3
expect_allowed "v* tag"
run_guard 1 push 1 refs/tags/1.2.3
expect_refused "non-v tag"
run_guard 0 "" 0 ""
expect_refused "missing event and ref"
run_guard 1 push 0 ""
expect_refused "missing ref"
run_guard 0 "" 1 refs/heads/master
expect_refused "missing event"
run_guard 1 "" 1 refs/heads/master
expect_refused "empty event"
run_guard 1 push 1 ""
expect_refused "empty ref"

if [ "$FAIL" -eq 0 ]; then
  echo "PASS: ci-runner-guard ($PASS cases)"
  exit 0
else
  echo "FAIL: ci-runner-guard ($FAIL failure(s), $PASS passed)"
  exit 1
fi
