#!/usr/bin/env bash
# probe-docker.sh — the conformance lanes' pre-flight container probe
# (SPEC-049 M4 / AC4).
#
# Runs the pinned one-shot command `docker run --rm --network=none
# chief-conformance:cdt-714 true` before a lane's first container run and
# before each later wave. The probe mounts nothing and never pulls: the image
# is built locally and pinned (AC5), and an absent image is the lanes'
# existing fail-closed check, not this probe's.
#
# Success: exit 0, stdout stays empty.
#
# Failure: exit 1; the docker error text and the operator action
# ("restart Docker Desktop / wsl --shutdown, then rerun") go to stderr.
#
# Halt-card plane (SPEC-033 M13): when an autopilot card context is present in
# the environment (DEVTEAM_HALT_CARD_TICKET + DEVTEAM_HALT_CARD_RUN_ID +
# DEVTEAM_HALT_CARD_WORKFLOW, all present and valid), the failure appends
# exactly ONE halt card through skills/autopilot/append-card.sh — the ONE
# writer — resolved through skills/plugin-dir.sh's PDH stanza, never a
# hard-coded path, and invoked as a subprocess, never sourced. The card
# mirrors the C13 halt-card shape: gate ship-choice, decision halt,
# decided_by auto, bump null, confidence 95, blocking_condition 1, actor
# orchestrator. The rationale carries the docker error text and the operator
# action. When the context is absent or malformed, or the plugin root or the
# writer is unavailable (bare CI, a human terminal), the card text prints on
# stderr instead and the halt stands. The probe never ends its turn with a
# question.

set -euo pipefail

PROG="probe-docker.sh"
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
IMAGE="chief-conformance:cdt-714"
DOCKER_BIN=${DOCKER_BIN:-$(command -v docker 2>/dev/null || printf '%s' /home/devteam/bin/docker)}
ACTION="restart Docker Desktop / wsl --shutdown, then rerun"

if [ $# -gt 0 ]; then
  echo "usage: $PROG" >&2
  exit 2
fi

# ---- card context (env; untrusted, so validate before any use) ---------------
# All three vars must be present and well-formed, or the run is bare: the card
# plane stays closed and only the stderr halt remains. A malformed value is
# never interpolated into a path or a writer call.
CARD_TICKET=${DEVTEAM_HALT_CARD_TICKET:-}
CARD_RUN_ID=${DEVTEAM_HALT_CARD_RUN_ID:-}
CARD_WORKFLOW=${DEVTEAM_HALT_CARD_WORKFLOW:-}

card_context_ok() {
  [ -n "$CARD_TICKET" ] || return 1
  [ -n "$CARD_RUN_ID" ] || return 1
  [ -n "$CARD_WORKFLOW" ] || return 1
  # the writer concatenates ticket_id into a file path — same charset it
  # enforces itself, checked here before anything else touches the value
  case $CARD_TICKET in *[!A-Za-z0-9_-]*) return 1 ;; esac
  case $CARD_RUN_ID in *[!A-Za-z0-9._-]*) return 1 ;; esac
  case $CARD_WORKFLOW in
    orchestrate|kickoff|epic) ;;
    *) return 1 ;;
  esac
  return 0
}

# one_line TEXT — one line, no control characters (the card writer rejects
# both), squeezed whitespace.
one_line() {
  printf '%s' "$1" | tr '\t\r\n' '   ' | tr -d '\000-\010\013\014\016-\037' \
    | sed -e 's/  */ /g' -e 's/^ //' -e 's/ $//'
}

# ---- plugin root: the SPEC-002 PDH stanza, plus the checkout this probe
# lives in (the probe sits inside the plugin repo tree, so its own root is a
# valid plugin root even when the caller's cwd is not).
plugin_root_is_devteam() {
  [ -f "$1/skills/plugin-dir.sh" ] || return 1
  [ -f "$1/.claude-plugin/plugin.json" ] || return 1
  grep -qF '"name": "dev-team"' "$1/.claude-plugin/plugin.json" 2>/dev/null
}

resolve_writer() {
  WRITER=""
  local PDH="" _self _pr _mp
  # CLAUDE_PLUGIN_ROOT carries the canonical stanza's own check: the host set
  # it to the plugin root, so plugin-dir.sh's presence is the gate.
  if [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ]; then
    PDH=$CLAUDE_PLUGIN_ROOT
  fi
  if [ -z "$PDH" ]; then
    _self=$(CDPATH= cd -- "$HERE/../../../../../" 2>/dev/null && pwd) || _self=""
    if [ -n "$_self" ] && plugin_root_is_devteam "$_self"; then
      PDH=$_self
    fi
  fi
  if [ -z "$PDH" ] && plugin_root_is_devteam "$PWD"; then
    PDH=$PWD
  fi
  if [ -z "$PDH" ]; then
    _pr='${CLAUDE_PLUGIN_ROOT}'
    if [ "${_pr#\$}" != "$_pr" ] && plugin_root_is_devteam "$_pr"; then
      PDH=$_pr
    fi
  fi
  if [ -z "$PDH" ] && [ -n "${HOME:-}" ]; then
    for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do
      if plugin_root_is_devteam "${_mp%/}"; then
        PDH=${_mp%/}
        break
      fi
    done
  fi
  if [ -z "$PDH" ]; then
    # the cache dir is absent on a bare host — find exits 1, so the capture is
    # guarded (set -e would otherwise kill the probe mid-resolution)
    PDH=$(find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname) || PDH=""
    [ -n "$PDH" ] && plugin_root_is_devteam "$PDH" || PDH=""
  fi
  [ -n "$PDH" ] || return 0
  WRITER=$(bash "$PDH/skills/plugin-dir.sh" file skills/autopilot/append-card.sh 2>/dev/null) || WRITER=""
  [ -n "$WRITER" ] && [ -f "$WRITER" ] || WRITER=""
  return 0
}

write_card() {
  # RATIONALE is built before the call and is one line, control-char free, and
  # capped under the writer's 1000-character limit; the writer re-validates
  # everything and hard-fails (exit 64) on any violation.
  if [ -z "$WRITER" ]; then
    printf '%s\n' "$PROG: halt card NOT persisted (append-card.sh unavailable — bare run): $RATIONALE" >&2
    return 0
  fi
  local RC2=0
  bash "$WRITER" "$CARD_WORKFLOW" "$CARD_TICKET" ship-choice halt auto \
    null 95 1 "$CARD_RUN_ID" 0 0 orchestrator "$RATIONALE" || RC2=$?
  if [ "$RC2" -eq 0 ]; then
    printf '%s\n' "$PROG: halt card appended (skills/autopilot/append-card.sh) — ticket $CARD_TICKET" >&2
  else
    printf '%s\n' "$PROG: halt card NOT persisted (append-card.sh exit $RC2) — card text: $RATIONALE" >&2
  fi
  return 0
}

# ---- the probe ---------------------------------------------------------------
RC=0
ERR=$("$DOCKER_BIN" run --rm --network=none "$IMAGE" true 2>&1) || RC=$?
if [ "$RC" -eq 0 ]; then
  exit 0
fi

ERR_LINE=$(one_line "${ERR:-}")
[ -n "$ERR_LINE" ] || ERR_LINE="(docker produced no error output)"
# capped so the rationale always fits the writer's 1000-character limit
ERR_LINE=${ERR_LINE:0:700}
RATIONALE=$(printf '%s' "Pre-flight container probe failed: docker run --rm --network=none $IMAGE true exited $RC — $ERR_LINE. Operator action: $ACTION. Halting before container work; rerun once Docker is healthy.")

{
  printf '%s\n' "$PROG: pre-flight container probe failed (exit $RC): docker run --rm --network=none $IMAGE true"
  printf '%s\n' "$ERR_LINE"
  printf '%s\n' "Operator action: $ACTION"
} >&2

if card_context_ok; then
  resolve_writer
  write_card
elif [ -n "$CARD_TICKET" ] || [ -n "$CARD_RUN_ID" ] || [ -n "$CARD_WORKFLOW" ]; then
  printf '%s\n' "$PROG: card context present but invalid — card skipped, the halt stands: $RATIONALE" >&2
fi

exit 1
