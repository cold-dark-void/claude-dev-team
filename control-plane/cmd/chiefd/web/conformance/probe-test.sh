#!/usr/bin/env bash
# probe-test.sh — the suite for the lanes' pre-flight container probe
# (SPEC-049 AC4's Verify entry).
#
# Hermetic: a fake `docker` on PATH (the skills/control-plane/test.sh FAKE_BIN
# pattern) answers the probe's one container command; the card case points the
# probe's PDH stanza at a stub plugin dir whose plugin-dir.sh resolves the REAL
# worktree skills/autopilot/append-card.sh, and every case runs with cwd inside
# a scratch git repo so the writer's card lands there — the suite never writes
# a real card. HOME is sandboxed in every case, so the stanza's
# marketplace/cache fallbacks have nothing to find, and a self-guard compares
# the main checkout's would-be card file before and after the run.
#
# Cases:
#   1. a failing probe exits 1 with the docker error text and the operator
#      action on stderr, empty stdout, one docker call, and no card.
#   2. a failing probe inside a valid autopilot card context appends exactly
#      ONE halt card through append-card.sh — the M13 frozen key order, gate
#      ship-choice, decision halt, decided_by auto, bump null, confidence 95,
#      blocking_condition 1, actor orchestrator — and its rationale carries
#      the docker error text and the operator action.
#   3. a failing probe with a card context but no resolvable writer prints the
#      card text on stderr and still halts (the bare-run path).
#   4. a passing probe exits 0 with empty output, exactly one `docker run`,
#      and no `-v` flag anywhere in it — and writes no card even when a card
#      context is present.
#   5. a malformed card context (bad charset) writes no card and still halts.
#   6. a partial card context writes no card and still halts.
#
# No LLM, no network, no real Docker. Exit: 0 when every counted case passes.

set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PROBE="$HERE/probe-docker.sh"
ROOT=$(CDPATH= cd -- "$HERE/../../../../../" && pwd)
WRITER="$ROOT/skills/autopilot/append-card.sh"

PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); printf 'PASS: %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf 'FAIL: %s\n' "$1"; }

TMP=$(mktemp -d "${TMPDIR:-/tmp}/probe-docker-test.XXXXXX")
if [ ! -d "$TMP" ]; then
  echo "probe-test.sh: cannot create a scratch directory" >&2
  exit 1
fi
trap 'rm -rf "$TMP"' EXIT INT TERM

# Self-guard anchor: the card file a stray writer call would touch in the main
# checkout (the writer resolves MROOT from the cwd's git common dir). The suite
# snapshots it and asserts it unchanged at the end.
_gc=$(git -C "$HERE" rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) || MROOT=$(pwd)
MAIN_CARD="$MROOT/.claude/autopilot/CDT-999-PROBE.jsonl"
MAIN_CARD_BEFORE=""
[ -f "$MAIN_CARD" ] && MAIN_CARD_BEFORE=$(cat "$MAIN_CARD")

FAKE_BIN="$TMP/fakebin"
HOME_SANDBOX="$TMP/home"
PLUGIN_STUB="$TMP/plugin"
EMPTY_PLUGIN="$TMP/empty-plugin"
GITROOT_CARD="$TMP/gitroot-card"
GITROOT_PASS="$TMP/gitroot-pass"
GITROOT_BAD="$TMP/gitroot-bad"
LOG="$TMP/docker-args.log"
ERRFILE="$TMP/probe-stderr"

mkdir -p "$FAKE_BIN" "$HOME_SANDBOX" "$PLUGIN_STUB/skills" \
  "$EMPTY_PLUGIN" "$GITROOT_CARD" "$GITROOT_PASS" "$GITROOT_BAD"
git -C "$GITROOT_CARD" init -q
git -C "$GITROOT_PASS" init -q
git -C "$GITROOT_BAD" init -q

: >"$LOG"
cat >"$FAKE_BIN/docker" <<FAKE
#!/usr/bin/env bash
# fake docker — logs argv one line per call; fails with the daemon ENOSPC
# error (the CDT-763 round-7 shape) when PROBE_FAKE_DOCKER_FAIL=1.
printf '%s\n' "\$*" >>"$LOG"
if [ "\${PROBE_FAKE_DOCKER_FAIL:-0}" = "1" ]; then
  printf '%s\n' 'Error response from daemon: error creating overlay mount to /var/lib/docker/overlay2/cdt785: no space left on device' >&2
  exit 1
fi
exit 0
FAKE
chmod +x "$FAKE_BIN/docker"

cat >"$PLUGIN_STUB/skills/plugin-dir.sh" <<FAKE
#!/usr/bin/env bash
# stub plugin-dir.sh — answers \`file skills/autopilot/append-card.sh\` with the
# real worktree writer, so the card case exercises append-card.sh itself
# (SPEC-033 M13's single writer) and never invents a second one.
if [ "\${1:-}" = file ] && [ "\${2:-}" = skills/autopilot/append-card.sh ]; then
  printf '%s\n' "$WRITER"
  exit 0
fi
printf 'stub plugin-dir.sh: unsupported query: %s\n' "\$*" >&2
exit 64
FAKE

# run_probe MODE CWD [ENV=VALUE ...] — runs the probe hermetically from CWD
# and captures rc/stdout/stderr. MODE picks the plugin root the stanza sees:
# stub (the stub dir), absent (a dir without skills/plugin-dir.sh; HOME and
# cwd also sandboxed so no marketplace/cache fallback can hit), none (unset,
# bare). CWD must not be the plugin checkout unless the case wants the
# stanza's cwd branch — every card case uses a scratch git repo instead, so a
# stray writer call can never land a card in the real checkout.
run_probe() {
  _mode=$1; shift
  _runcwd=$1; shift
  case $_mode in
    stub)   _plugin=$PLUGIN_STUB ;;
    absent) _plugin=$EMPTY_PLUGIN ;;
    *)      _plugin="" ;;
  esac
  _env=(PATH="$FAKE_BIN:$PATH" HOME="$HOME_SANDBOX" TMPDIR="$TMP")
  [ -n "$_plugin" ] && _env+=("CLAUDE_PLUGIN_ROOT=$_plugin")
  cd "$_runcwd" || { fail "run_probe: cannot cd into $_runcwd"; return 1; }
  : >"$LOG"
  RUN_TARGET=${PROBE_TEST_TARGET:-$PROBE}
  RUN_RC=0
  RUN_OUT=$(env -i "${_env[@]}" "$@" bash "$RUN_TARGET" 2>"$ERRFILE") || RUN_RC=$?
  RUN_ERR=$(cat "$ERRFILE")
  cd "$TMP" || cd /
}

# no_card_file ROOT LABEL — the card plane stayed closed: no writer call left a
# card in the case's git repo, the sandbox HOME, or the scratch root.
no_card_file() {
  for d in "$1/.claude/autopilot" "$HOME_SANDBOX/.claude/autopilot" "$TMP/.claude/autopilot"; do
    if [ -e "$d" ]; then
      fail "$2: a card was written to $d"
      return 1
    fi
  done
  pass "$2"
  return 0
}

# the M13 frozen top-level key order (SPEC-033 M13; CDT-126/223/224/721 additive)
CARD_KEYS='schema_version type ts run_id workflow ticket_id gate decision decided_by bump confidence blocking_condition council_tier grading_reason max_loc rationale budget actor advisor'

echo "=== case 1: failing probe, bare run — halt text, no card ==="
run_probe none "$TMP" PROBE_FAKE_DOCKER_FAIL=1
if [ "$RUN_RC" -eq 1 ]; then
  pass "case 1: failing probe exits 1"
else
  fail "case 1: failing probe exits $RUN_RC, want 1"
fi
[ -z "$RUN_OUT" ] && pass "case 1: stdout empty" || fail "case 1: stdout not empty: $RUN_OUT"
case $RUN_ERR in
  *"no space left on device"*) pass "case 1: stderr carries the docker error text" ;;
  *) fail "case 1: stderr misses the docker error text — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"restart Docker Desktop / wsl --shutdown, then rerun"*) pass "case 1: stderr carries the operator action" ;;
  *) fail "case 1: stderr misses the operator action — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"halt card"*) fail "case 1: stderr mentions a card with no card context" ;;
  *) pass "case 1: no card attempted (no card line on stderr)" ;;
esac
LINES=$(wc -l <"$LOG")
[ "$LINES" -eq 1 ] && pass "case 1: exactly one docker call" || fail "case 1: $LINES docker calls, want 1"

echo "=== case 2: failing probe + card context — ONE halt card via append-card.sh ==="
CARD_FILE="$GITROOT_CARD/.claude/autopilot/CDT-999-PROBE.jsonl"
run_probe stub "$GITROOT_CARD" PROBE_FAKE_DOCKER_FAIL=1 \
  DEVTEAM_HALT_CARD_TICKET=CDT-999-PROBE \
  DEVTEAM_HALT_CARD_RUN_ID=orchestrate-CDT-999-PROBE-1796838328 \
  DEVTEAM_HALT_CARD_WORKFLOW=epic
if [ "$RUN_RC" -eq 1 ]; then
  pass "case 2: failing probe inside a card context still exits 1"
else
  fail "case 2: failing probe inside a card context exits $RUN_RC, want 1"
fi
if [ -f "$CARD_FILE" ]; then
  pass "case 2: the halt card landed in the sandbox card file"
else
  fail "case 2: no card file at $CARD_FILE — stderr: $RUN_ERR"
fi
N_CARDS=0
[ -f "$CARD_FILE" ] && N_CARDS=$(wc -l <"$CARD_FILE")
[ "$N_CARDS" -eq 1 ] && pass "case 2: exactly one card line" || fail "case 2: $N_CARDS card lines, want 1"
if [ -f "$CARD_FILE" ] && jq -e '
    .type == "autopilot_decision"
    and .schema_version == 1
    and .gate == "ship-choice"
    and .decision == "halt"
    and .decided_by == "auto"
    and .bump == null
    and .confidence == 95
    and .blocking_condition == 1
    and .council_tier == null
    and .max_loc == null
    and .actor == "orchestrator"
    and .ticket_id == "CDT-999-PROBE"
    and .run_id == "orchestrate-CDT-999-PROBE-1796838328"
    and .workflow == "epic"' "$CARD_FILE" >/dev/null 2>&1; then
  pass "case 2: card fields mirror the C13 halt-card shape (gate ship-choice, halt, auto, bump null, bc 1, 95)"
else
  fail "case 2: card fields wrong — $(cat "$CARD_FILE" 2>/dev/null | head -c 400)"
fi
if [ -f "$CARD_FILE" ] && [ "$(jq -r 'keys_unsorted | join(" ")' "$CARD_FILE" 2>/dev/null)" = "$CARD_KEYS" ]; then
  pass "case 2: the M13 frozen key order holds"
else
  fail "case 2: key order drifted — $(jq -r 'keys_unsorted | join(" ")' "$CARD_FILE" 2>/dev/null)"
fi
if [ -f "$CARD_FILE" ]; then
  R=$(jq -r '.rationale' "$CARD_FILE")
  case $R in
    *"no space left on device"*) pass "case 2: the card rationale carries the docker error text" ;;
    *) fail "case 2: the card rationale misses the docker error text — $R" ;;
  esac
  case $R in
    *"restart Docker Desktop / wsl --shutdown, then rerun"*) pass "case 2: the card rationale carries the operator action" ;;
    *) fail "case 2: the card rationale misses the operator action — $R" ;;
  esac
  case $R in
    *\?) fail "case 2: the card rationale ends with a question — $R" ;;
    *) pass "case 2: the card rationale never ends with a question" ;;
  esac
  [ "${#R}" -le 1000 ] && pass "case 2: the rationale fits the writer's 1000-char limit" \
    || fail "case 2: rationale over the writer's limit (${#R})"
fi
case $RUN_ERR in
  *"halt card appended"*) pass "case 2: stderr names the appended card" ;;
  *) fail "case 2: stderr does not name the appended card — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"no space left on device"*) pass "case 2: stderr still carries the docker error text" ;;
  *) fail "case 2: stderr lost the docker error text — $RUN_ERR" ;;
esac

echo "=== case 3: card context, writer absent — card text on stderr, halt stands ==="
mkdir -p "$TMP/copy"
cp "$PROBE" "$TMP/copy/probe-docker.sh"
PROBE_TEST_TARGET=$TMP/copy/probe-docker.sh \
  run_probe absent "$TMP" PROBE_FAKE_DOCKER_FAIL=1 \
  DEVTEAM_HALT_CARD_TICKET=CDT-999-PROBE \
  DEVTEAM_HALT_CARD_RUN_ID=orchestrate-CDT-999-PROBE-1796838328 \
  DEVTEAM_HALT_CARD_WORKFLOW=epic
unset PROBE_TEST_TARGET
if [ "$RUN_RC" -eq 1 ]; then
  pass "case 3: the halt stands when the writer is absent"
else
  fail "case 3: exits $RUN_RC with the writer absent, want 1"
fi
case $RUN_ERR in
  *"no space left on device"*) pass "case 3: stderr carries the docker error text" ;;
  *) fail "case 3: stderr misses the docker error text — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"restart Docker Desktop / wsl --shutdown, then rerun"*) pass "case 3: stderr carries the operator action" ;;
  *) fail "case 3: stderr misses the operator action — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"NOT persisted"*) pass "case 3: stderr names the unpersisted card (the bare-run path)" ;;
  *) fail "case 3: stderr does not name the unpersisted card — $RUN_ERR" ;;
esac
no_card_file "$TMP" "case 3: no card file anywhere"

echo "=== case 4: passing probe — one docker run, no -v, no card ==="
run_probe stub "$GITROOT_PASS" PROBE_FAKE_DOCKER_FAIL=0 \
  DEVTEAM_HALT_CARD_TICKET=CDT-999-PROBE \
  DEVTEAM_HALT_CARD_RUN_ID=orchestrate-CDT-999-PROBE-1796838328 \
  DEVTEAM_HALT_CARD_WORKFLOW=epic
if [ "$RUN_RC" -eq 0 ]; then
  pass "case 4: passing probe exits 0"
else
  fail "case 4: passing probe exits $RUN_RC, want 0 — stderr: $RUN_ERR"
fi
[ -z "$RUN_OUT" ] && pass "case 4: stdout empty on success" || fail "case 4: stdout not empty: $RUN_OUT"
[ -z "$RUN_ERR" ] && pass "case 4: stderr quiet on success" || fail "case 4: stderr not quiet: $RUN_ERR"
LINES=$(wc -l <"$LOG")
[ "$LINES" -eq 1 ] && pass "case 4: exactly one docker call" || fail "case 4: $LINES docker calls, want 1"
ARG_LINE=$(sed -n '1p' "$LOG")
[ "$ARG_LINE" = "run --rm --network=none chief-conformance:cdt-714 true" ] \
  && pass "case 4: the probe runs the pinned one-shot command" \
  || fail "case 4: probe ran: $ARG_LINE"
case $ARG_LINE in
  *" -v "*|"-v "*|*" -v") fail "case 4: a -v flag appears in the probe's docker call" ;;
  *) pass "case 4: no -v flag anywhere in the docker call" ;;
esac
no_card_file "$GITROOT_PASS" "case 4: a passing probe writes no card even inside a card context"

echo "=== case 5: malformed card context (charset) — no card, halt stands ==="
run_probe stub "$GITROOT_BAD" PROBE_FAKE_DOCKER_FAIL=1 \
  DEVTEAM_HALT_CARD_TICKET=../../evil \
  DEVTEAM_HALT_CARD_RUN_ID=orchestrate-CDT-999-PROBE-1796838328 \
  DEVTEAM_HALT_CARD_WORKFLOW=epic
[ "$RUN_RC" -eq 1 ] && pass "case 5: the halt stands on a malformed ticket id" \
  || fail "case 5: exits $RUN_RC, want 1"
case $RUN_ERR in
  *"no space left on device"*) pass "case 5: stderr still carries the docker error text" ;;
  *) fail "case 5: stderr lost the docker error text — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"restart Docker Desktop / wsl --shutdown, then rerun"*) pass "case 5: stderr still carries the operator action" ;;
  *) fail "case 5: stderr lost the operator action — $RUN_ERR" ;;
esac
case $RUN_ERR in
  *"card context present but invalid"*) pass "case 5: stderr names the skipped card" ;;
  *) fail "case 5: stderr does not name the skipped card — $RUN_ERR" ;;
esac
no_card_file "$GITROOT_BAD" "case 5: an unvalidated context never reaches the writer"

echo "=== case 6: partial card context — no card, halt stands ==="
run_probe stub "$GITROOT_BAD" PROBE_FAKE_DOCKER_FAIL=1 \
  DEVTEAM_HALT_CARD_TICKET=CDT-999-PROBE
[ "$RUN_RC" -eq 1 ] && pass "case 6: the halt stands on a partial card context" \
  || fail "case 6: exits $RUN_RC, want 1"
case $RUN_ERR in
  *"card context present but invalid"*) pass "case 6: stderr names the skipped card" ;;
  *) fail "case 6: stderr does not name the skipped card — $RUN_ERR" ;;
esac
no_card_file "$GITROOT_BAD" "case 6: a partial context writes no card"

MAIN_CARD_AFTER=""
[ -f "$MAIN_CARD" ] && MAIN_CARD_AFTER=$(cat "$MAIN_CARD")
if [ "$MAIN_CARD_BEFORE" = "$MAIN_CARD_AFTER" ]; then
  pass "self-guard: the suite wrote no real card into the checkout"
else
  fail "self-guard: $MAIN_CARD changed during the suite"
fi

echo
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ]
