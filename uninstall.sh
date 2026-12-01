#!/usr/bin/env bash
set -euo pipefail

# Uninstall claude-dev-team from opencode.
# Both the agent copies and the command stubs are generated, not symlinked.
# The stub directory is removed only when every entry carries install.sh's
# generator marker, so a foreign opencode/commands/dev-team directory is never deleted.
# Dev-team model pins in opencode.json are removed with them.

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

OPCODE_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/opencode"
AGENT_DIR="$OPCODE_DIR/agents/dev-team"
CMD_DIR="$OPCODE_DIR/commands/dev-team"
# install.sh writes this frontmatter key into every generated command stub.
STUB_MARKER='dev-team:generated-stub'
CONFIG="$OPCODE_DIR/opencode.json"

DRY_RUN=false
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=true ;;
    *) echo "unknown flag: $arg" >&2; exit 64 ;;
  esac
done

if ! command -v opencode >/dev/null 2>&1 && [ ! -d "$OPCODE_DIR" ]; then
  echo "Warning: opencode not detected (no 'opencode' on PATH and $OPCODE_DIR does not exist)."
  echo "Skipping uninstall — nothing was removed."
  exit 0
fi

PIN_AGENTS="ic4 qa devops pm tech-lead ic5 ds"

clear_pins() {
  [ -f "$CONFIG" ] || return 0
  if ! command -v jq >/dev/null 2>&1; then
    echo "Note: 'jq' not found — dev-team model pins in $CONFIG were left in place." >&2
    return 0
  fi
  if ! jq -e . "$CONFIG" >/dev/null 2>&1; then
    echo "opencode.json is not strict JSON. Model pins were left in place." >&2
    return 1
  fi
  local filter="." a tmp
  for a in $PIN_AGENTS; do
    filter="$filter | del(.agent[\"$a\"])"
  done
  if $DRY_RUN; then
    echo "would clear dev-team model pins in $CONFIG"
    return 0
  fi
  tmp=$(mktemp "${TMPDIR:-/tmp}/opencode.json.XXXXXX")
  if ! jq "$filter" "$CONFIG" > "$tmp"; then
    rm -f "$tmp"
    echo "jq failed clearing model pins. Nothing else was removed." >&2
    return 1
  fi
  mv "$tmp" "$CONFIG"
}

# Ours only when the directory holds at least one entry and every entry is a
# generated stub: a regular .md file carrying install.sh's marker line. A
# subdirectory, a hidden file, a non-.md file, an unmarked .md, or an empty
# directory is the user's. Counting via find (not a glob) so dotfiles count as
# entries; any count mismatch refuses.
all_generated_stubs() {
  local total stubs
  total=$(find "$CMD_DIR" -mindepth 1 -maxdepth 1 2>/dev/null | wc -l | tr -d ' ')
  [ "$total" -gt 0 ] || return 1
  stubs=$(find "$CMD_DIR" -mindepth 1 -maxdepth 1 -type f -name '*.md' \
    -exec grep -lF "$STUB_MARKER" {} \; 2>/dev/null | wc -l | tr -d ' ')
  [ "$stubs" -eq "$total" ]
}

remove_commands() {
  if [ -L "$CMD_DIR" ]; then
    echo "refusing to remove $CMD_DIR (it is a symlink, not a generated directory)" >&2
    return 1
  fi
  if [ ! -d "$CMD_DIR" ]; then
    echo "Not found: $CMD_DIR"
    return 0
  fi
  if ! all_generated_stubs; then
    echo "refusing to remove $CMD_DIR (not the generated dev-team stub directory)" >&2
    return 1
  fi
  if $DRY_RUN; then
    echo "would remove: $CMD_DIR"
  else
    rm -rf "$CMD_DIR"
    echo "Removed $CMD_DIR"
  fi
}

remove_agents() {
  if [ -L "$AGENT_DIR" ]; then
    echo "refusing to remove $AGENT_DIR (it is a symlink, not a generated directory)" >&2
    return 1
  fi
  if [ -d "$AGENT_DIR" ]; then
    if $DRY_RUN; then
      echo "would remove: $AGENT_DIR"
    else
      rm -rf "$AGENT_DIR"
      echo "Removed $AGENT_DIR"
    fi
    return 0
  fi
  echo "Not found: $AGENT_DIR"
}

# A jq failure stops before any directory is removed. A refusal to remove the
# commands entry must not skip the generated agents directory.
clear_pins || exit 1
rc=0
remove_agents || rc=1
remove_commands || rc=1
[ "$rc" -eq 0 ] || exit "$rc"

if $DRY_RUN; then
  echo "Dry run — no changes made."
else
  echo "Uninstalled claude-dev-team from opencode"
fi
