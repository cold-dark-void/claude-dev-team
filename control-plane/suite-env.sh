#!/usr/bin/env bash
# control-plane/suite-env.sh — the shared preamble of the control-plane suite
# drivers (CDT-846, SPEC-055 AC6): the go-toolchain skip, the isolated record
# root, and the journal path under it.
#
# Source it, then call `suite_env_prepare <slug>`. It sets `$GO` to the go
# binary (skipping the suite with exit 77 when the toolchain is absent), builds
# `$SUITE_TMP` under `mktemp -d` (honoring `$TMPDIR`), exports
# `DEVTEAM_MROOT`/`DEVTEAM_RUN_DB` at a record root inside it, and arranges for
# the whole tree to be removed on exit. The live record root and the live
# chiefd on :8090 are out of reach by construction (S49), and a driver that
# forgets the isolation cannot produce it from here.
#
# A driver whose Go block is optional (its own `*_GO=0` flag) sets
# `SUITE_GO_OPTIONAL=1` before the call: with no toolchain it then gets an empty
# `$GO` and keeps running its non-Go rows, and it must not call `$GO` at all.

suite_env_prepare() {
  slug="$1"
  if [ -z "$slug" ]; then
    echo "FAIL: suite_env_prepare needs a slug" >&2
    exit 1
  fi
  GO=$(command -v go || true)
  if [ -z "$GO" ]; then
    if [ "${SUITE_GO_OPTIONAL:-0}" = "1" ]; then
      echo "NOTE: no go toolchain on PATH — the driver's Go block is its own to skip"
    else
      echo "SKIP: go toolchain not on PATH"
      exit 77
    fi
  fi
  SUITE_TMP=$(mktemp -d "${TMPDIR:-/tmp}/${slug}.XXXXXX") || {
    echo "FAIL: cannot build the suite's temp root" >&2
    exit 1
  }
  trap 'rm -rf "$SUITE_TMP"' EXIT
  export DEVTEAM_MROOT="$SUITE_TMP/mroot"
  export DEVTEAM_RUN_DB="$SUITE_TMP/mroot/.claude/runs/run.db"
  mkdir -p "$DEVTEAM_MROOT" || {
    echo "FAIL: cannot build the suite's record root under $SUITE_TMP" >&2
    exit 1
  }
}
