#!/usr/bin/env bash
# SPEC-069 AC4: fail closed before a self-hosted runner starts a job.
set -u

if [ -z "${GITHUB_EVENT_NAME:-}" ] || [ -z "${GITHUB_REF:-}" ]; then
  echo "ci-runner-guard: GITHUB_EVENT_NAME and GITHUB_REF must be set" >&2
  exit 1
fi

case "$GITHUB_EVENT_NAME" in
  pull_request|pull_request_target)
    echo "ci-runner-guard: refusing $GITHUB_EVENT_NAME job" >&2
    exit 1
    ;;
esac

case "$GITHUB_REF" in
  refs/heads/master|refs/tags/v*)
    exit 0
    ;;
  *)
    echo "ci-runner-guard: refusing ref $GITHUB_REF" >&2
    exit 1
    ;;
esac
