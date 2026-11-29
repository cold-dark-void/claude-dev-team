#!/usr/bin/env bash
# slug-grammar.sh — the ONE model-slug grammar + prefix roster seam (SPEC-037 M37, CDT-603).
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
#   slug-grammar.sh --check <slug>
#   slug-grammar.sh --roster
#
# --check exit classes:
#   0   well-formed, prefix known (a bare slug is always known)
#   2   well-formed, prefix NOT in the roster (warn class; the caller decides)
#   1   malformed slug (reject class)
#   64  bad argv + usage
#
# --roster prints the known prefixes, one per line (built-in + local extension).
#
# Read-only: never writes any file.

set -euo pipefail

usage() {
  echo "usage: slug-grammar.sh {--check <slug>|--roster}" >&2
  exit 64
}

# Built-in roster: provider/namespace prefixes the plugin's hosts are known to
# spawn. Bare slugs (tier aliases, host-native names) never consult this list.
# The roster is a warn baseline, not a gate: a new family belongs in the local
# extension file, which keeps this list from becoming a hard-coded host model.
BUILTIN_PREFIXES="anthropic openai google bedrock vertex azure groq mistral ollama lmstudio deepseek xai grok local-llama spark-tf studio-tf vault-llama vault-strata"

# Same rule as worktree-lib.sh resolve_mroot (SPEC-037 M1).
resolve_mroot() {
  local _gc
  if _gc=$(git rev-parse --git-common-dir 2>/dev/null); then
    MROOT=$(cd "$(dirname "$_gc")" && pwd)
  else
    MROOT=$(pwd)
  fi
}

# Operator-owned extension: { "prefixes": ["acme", ...] } — same directory as
# models.local.json, shared across worktrees, gitignored by the writer fence.
EXT_FILE() {
  resolve_mroot
  printf '%s' "$MROOT/.claude/dev-team/model-prefixes.local.json"
}

roster() {
  local f
  printf '%s\n' $BUILTIN_PREFIXES
  f=$(EXT_FILE)
  [ -f "$f" ] || return 0
  if command -v jq >/dev/null 2>&1 && jq -e '.prefixes | type == "array"' "$f" >/dev/null 2>&1; then
    jq -r '.prefixes[] | select(type == "string") | select(length > 0)' "$f"
  else
    echo "model-map: prefix roster extension ignored (unparseable): $f" >&2
  fi
}

check() {
  local slug=$1 prefix p roster_list
  [ -n "$slug" ] || return 1
  [ "${#slug}" -le 120 ] || return 1
  # Grammar: [A-Za-z0-9._:+~-] segments, one slash separator, at most two
  # segments (provider/model). No leading/trailing/double slash. Whitespace,
  # shell metacharacters, and glob characters are outside the character class.
  case "$slug" in
    *[!A-Za-z0-9._:+~/-]*) return 1 ;;
    /*|*/|*//*|*/*/*) return 1 ;;
  esac
  case "$slug" in
    */*) prefix=${slug%%/*} ;;
    *) return 0 ;;  # bare slug: host-native name, always known
  esac
  roster_list=$(roster)
  for p in $roster_list; do
    if [ "$p" = "$prefix" ]; then
      return 0
    fi
  done
  return 2
}

[ -n "${1:-}" ] || usage
case "$1" in
  --check)
    [ $# -eq 2 ] || usage
    check "$2"
    ;;
  --roster)
    [ $# -eq 1 ] || usage
    roster
    ;;
  *)
    usage
    ;;
esac
exit 0
