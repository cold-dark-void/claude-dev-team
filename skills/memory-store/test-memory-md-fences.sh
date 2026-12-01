#!/usr/bin/env bash
# skills/memory-store/test-memory-md-fences.sh — SPEC-021 wp-1-12-fence-state
# ACs (CDT-264 [07 F-2]: `# lint-ok` inside SQL strings in skills/memory/SKILL.md).
# Runs three `sqlite3` fences of skills/memory/SKILL.md in fresh shells against a
# real fixture DB (schema.sql). Each fence used to hold a waiver INSIDE a
# double-quoted SQL string, so sqlite3 got `# lint-ok: C1` as SQL text (parse
# error) and the fence returned nothing. Each fence now rebuilds its own input
# and the waiver is gone.
#
#   Step 5 (distill)   "Determine which agents to process": without --agent the
#                      threshold comes from config and the agents over it are found
#   Step 10.1 (deep)   tier-1 digests are listed, with and without --agent
#   Step 10.5 (deep)   the valid source IDs of a digest are collected
#   stats Step 3       (WP 1-13, CDT-262) the "Embed errors:" line counts the embed
#                      lines of <MROOT>/.claude/memory/.errors.log and prints none of them
#
# Hermetic: private TMPDIR/HOME (tests/lib/hermetic.sh). MEMORY_MD may name
# another revision of memory.md (bite-on-old-code run); default is this checkout.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DISTILL_MD="${DISTILL_MD:-$ROOT/skills/memory-store/modes/distill.md}"
HOST_MD="${HOST_MD:-$ROOT/skills/validate-memory/host-pipeline.md}"
STATS_MD="${STATS_MD:-$ROOT/skills/memory-store/modes/stats.md}"

# shellcheck source=../../tests/lib/hermetic.sh
. "$ROOT/tests/lib/hermetic.sh"
# shellcheck source=../../tests/lib/fence.sh
. "$ROOT/tests/lib/fence.sh"
# shellcheck source=../../tests/lib/skip.sh
. "$ROOT/tests/lib/skip.sh"
# shellcheck source=../../tests/lib/check.sh
. "$ROOT/tests/lib/check.sh"
hermetic_init
require_cmd sqlite3 git

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE

pass=0
fail=0

WORK="$HERMETIC_ROOT/work"
REPO="$WORK/repo"
mkdir -p "$REPO/.claude/memory"
( cd "$REPO" && git init -q . && git commit -q --allow-empty -m init ) || { echo "FATAL: fixture repo"; exit 1; }
DB="$REPO/.claude/memory/memory.db"
sqlite3 "$DB" < "$ROOT/skills/memory-store/schema.sql" > /dev/null || { echo "FATAL: schema"; exit 1; }
# pm: 3 raw rows (over threshold 2); ic5: 1 raw row. Two tier-1 digests (one per
# agent). ids 11/12/13 are sources of a digest: live, distilled, stale.
# Names are roster names: --agent is rejected unless it matches the roster.
sqlite3 "$DB" "
  UPDATE config SET value='2' WHERE key='distill_threshold';
  INSERT INTO memories(id, agent, type, content, tier) VALUES
    (1, 'pm', 'memory', 'pm raw one', 0), (2, 'pm', 'memory', 'pm raw two', 0),
    (3, 'pm', 'memory', 'pm raw three', 0), (4, 'ic5', 'memory', 'ic5 raw one', 0),
    (5, 'pm', 'digest', 'pm digest', 1), (6, 'ic5', 'digest', 'ic5 digest', 1);
  INSERT INTO memories(id, agent, type, content, tier, archived, archive_reason) VALUES
    (11, 'pm', 'memory', 'src live', 0, 0, NULL),
    (12, 'pm', 'memory', 'src distilled', 0, 1, 'distilled'),
    (13, 'pm', 'memory', 'src stale', 0, 1, 'stale');" || { echo "FATAL: fixture rows"; exit 1; }

# run_fence <fence-text> <prefix> [VAR=value ...] — fresh bash, cwd = the repo.
# A footer line (passed in $FOOTER) prints the variable the fence computed; the
# host model would carry on with it in the same way.
run_fence() {
  local text="$1" prefix="$2"; shift 2
  fence_exec "$prefix" "$REPO" "$text"$'\n'"${FOOTER:-}" "$@"
}
no_sql_error() { ! grep -qiE 'parse error|unrecognized token|syntax error|incomplete input' "$1.err"; }

# ---- extract ----------------------------------------------------------------
DISTILL="$(fence_nth "$DISTILL_MD" "## Step 5: Check distill_enabled" 2)"
DEEP101="$(fence_nth "$HOST_MD" "### Step 10.1" 1)"
DEEP105="$(fence_nth "$HOST_MD" "### Step 10.5" 2)"
for pair in "Step 5 (distill) agents:$DISTILL" "Step 10.1:$DEEP101" "Step 10.5 valid IDs:$DEEP105"; do
  if [ -n "${pair#*:}" ]; then pass_line "structural: ${pair%%:*} fence extracted"
  else fail_line "structural: ${pair%%:*} fence extracted (zero)"; fi
done

# planted negative control: a waiver inside a SQL string IS a sqlite3 parse error
ctl_err=$(sqlite3 "$DB" "SELECT 1  # lint-ok: C1
;" 2>&1 >/dev/null || true)
check "control: sqlite3 rejects a '# lint-ok' waiver inside a SQL string (got: ${ctl_err:-no error})" [ -n "$ctl_err" ]

# ---- distill: which agents -----------------------------------------------------
FOOTER='printf "AGENTS=%s\n" "$AGENTS"' run_fence "$DISTILL" "$WORK/d1"
check "distill without --agent: exits 0 (rc=$RUN_RC)" [ "$RUN_RC" -eq 0 ]
check "distill without --agent: no SQL error on stderr ($(head -c 120 "$WORK/d1.err"))" no_sql_error "$WORK/d1"
check "distill without --agent: finds the agent over the threshold (pm only)" grep -qx 'AGENTS=pm' "$WORK/d1.out"
check "distill without --agent: does not report 'No agents have enough'" bash -c '! grep -q "No agents have enough" "$1"' _ "$WORK/d1.out"

FOOTER='printf "AGENTS=%s\n" "$AGENTS"' run_fence "$DISTILL" "$WORK/d2" TARGET_AGENT=ic5
check "distill with --agent ic5: processes ic5 regardless of threshold" grep -qx 'AGENTS=ic5' "$WORK/d2.out"
run_fence "$DISTILL" "$WORK/d3" TARGET_AGENT=nope
check "distill rejects a non-roster --agent (rc=$RUN_RC)" [ "$RUN_RC" -eq 64 ]

# ---- validate --deep: digests and source IDs -----------------------------------
FOOTER='printf "DIGESTS=%s\n" "$DIGESTS"' run_fence "$DEEP101" "$WORK/v1"
check "deep 10.1 without --agent: no SQL error ($(head -c 120 "$WORK/v1.err"))" no_sql_error "$WORK/v1"
check "deep 10.1 without --agent: lists both tier-1 digests" bash -c 'grep -q "5|pm" "$1" && grep -q "6|ic5" "$1"' _ "$WORK/v1.out"

FOOTER='printf "DIGESTS=%s\n" "$DIGESTS"' run_fence "$DEEP101" "$WORK/v2" TARGET_AGENT=pm
check "deep 10.1 with --agent pm: lists only the pm digest" bash -c 'grep -q "5|pm" "$1" && ! grep -q "6|ic5" "$1"' _ "$WORK/v2.out"
run_fence "$DEEP101" "$WORK/v2bad" TARGET_AGENT=nope
check "deep 10.1 rejects a non-roster --agent (rc=$RUN_RC)" [ "$RUN_RC" -eq 64 ]

FOOTER='printf "VALID_IDS=%s\n" "$(echo "$VALID_IDS" | tr "\n" " ")"' run_fence "$DEEP105" "$WORK/v3" 'DISTILLED_FROM=[11,12,13]'
check "deep 10.5: exits 0 (rc=$RUN_RC)" [ "$RUN_RC" -eq 0 ]
check "deep 10.5: no SQL error ($(head -c 120 "$WORK/v3.err"))" no_sql_error "$WORK/v3"
check "deep 10.5: keeps the live and the distilled sources, drops the stale one" grep -qx 'VALID_IDS=11 12 ' "$WORK/v3.out"

# ---- stats: the embed error count (WP 1-13, CDT-262) ---------------------------
# Lines are written by the real writer (embed_log_error), so a format change in
# embed-common.sh breaks this test. The count is lines whose 2nd field is "embed".
STATS="$(fence_nth "$STATS_MD" "## Step 3: Gather and display stats" 1)"
if [ -n "$STATS" ]; then pass_line "structural: stats Step 3 fence extracted"
else fail_line "structural: stats Step 3 fence extracted (zero)"; fi

run_fence "$STATS" "$WORK/st0" CLAUDE_PLUGIN_ROOT="$ROOT"
check "stats, no .errors.log: exits 0 (rc=$RUN_RC)" [ "$RUN_RC" -eq 0 ]
check "stats, no .errors.log: no SQL error ($(head -c 120 "$WORK/st0.err"))" no_sql_error "$WORK/st0"
check "stats, no .errors.log: prints 'Embed errors: 0'" grep -qx 'Embed errors: 0' "$WORK/st0.out"

( . "$ROOT/skills/memory-store/embed-common.sh"
  embed_log_error "$REPO/.claude/memory" embed-one "memory 1: lembed embed failed: no such table SECRET-CONTENT"
  embed_log_error "$REPO/.claude/memory" migrate-md "chunk 2: lembed failed" )
printf '%s\n' '2026-01-01T00:00:00Z other site not an embed line' >> "$REPO/.claude/memory/.errors.log"
run_fence "$STATS" "$WORK/st2" CLAUDE_PLUGIN_ROOT="$ROOT"
check "stats, 2 embed lines + 1 foreign line: exits 0 (rc=$RUN_RC)" [ "$RUN_RC" -eq 0 ]
check "stats, 2 embed lines + 1 foreign line: prints 'Embed errors: 2'" grep -qx 'Embed errors: 2' "$WORK/st2.out"
check "stats: no log detail is printed (the detail can quote memory content)" bash -c '! grep -q "SECRET-CONTENT\|no such table" "$1"' _ "$WORK/st2.out"
check "control: the detail check would catch a printed log line" \
  bash -c 'printf "%s\n" "x no such table SECRET-CONTENT" | grep -q "SECRET-CONTENT\|no such table"'

# the count comes from embed_error_count in embed-common.sh (resolved through
# plugin-dir.sh); a plugin root without that file gives "unavailable", not a wrong 0
check "stats: the fence sources embed-common.sh through plugin-dir.sh and calls embed_error_count" \
  bash -c 'printf "%s\n" "$1" | grep -q "plugin-dir.sh\" file skills/memory-store/embed-common.sh" && printf "%s\n" "$1" | grep -q "embed_error_count"' _ "$STATS"
check "stats: the fence holds no copy of the awk counter" \
  bash -c '! printf "%s\n" "$1" | grep -q "\$2 == \"embed\""' _ "$STATS"
check "control: the copy check matches the old inline counter" \
  bash -c 'printf "%s\n" "$1" | grep -q "\$2 == \"embed\""' _ "EMBED_ERRORS=\$(awk '\$2 == \"embed\" { n++ } END { print n + 0 }' \"\$ERRLOG\")"
mkdir -p "$WORK/noplugin/skills"
cp "$ROOT/skills/plugin-dir.sh" "$WORK/noplugin/skills/plugin-dir.sh"
run_fence "$STATS" "$WORK/st3" CLAUDE_PLUGIN_ROOT="$WORK/noplugin"
check "stats, embed-common.sh unresolved: exits 0 (rc=$RUN_RC)" [ "$RUN_RC" -eq 0 ]
check "stats, embed-common.sh unresolved: prints 'Embed errors: unavailable ...', never a count" \
  bash -c 'grep -q "^Embed errors: unavailable" "$1" && ! grep -qx "Embed errors: [0-9]*" "$1"' _ "$WORK/st3.out"

echo "---"
echo "memory.md fence tests: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
