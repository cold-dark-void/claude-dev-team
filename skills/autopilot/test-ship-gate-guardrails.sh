#!/usr/bin/env bash
#
# skills/autopilot/test-ship-gate-guardrails.sh — SPEC-033 M14(k) static
# guardrail test (WP 1-14 T9).
#
# Static text asserts, plus the g12 executable freeze-mirror family. Starts no
# live council and no LLM. Writes only under a private TMPDIR (mutated copies
# of the real docs, for the bite tests; a git-init fixture MROOT holding the
# g12 fixture ledger, for the freeze-mirror checks).
#
# Covers SPEC-033 AC B (the 5 M14 guardrails), asserted in BOTH
# specs/core/SPEC-033-autopilot-policy.md and skills/autopilot/ship-gate-council.md:
#   g1 — M14 fires once per attempt, with exactly two cards.
#   g2 — BC7 is reused; no ninth BC is added.
#   g3 — no auto-clear, no self-answer past BC7, no auto re-run.
#   g4 — the M14(d) degraded rule is unchanged (byte-compared to a committed
#        golden extracted from base 1898468, plus the two ship-gate-council.md
#        §5 phrases it must keep).
#        g4-bite locates the mutation by the same (d)..(e) markers
#        extract_m14d uses, not a fixed line number; g4-bite2 re-proves that
#        after one line is inserted above the block (AC K).
#   g5 — `--council-tier` is the sole flag.
#   g6 — `ship-gate-verdict.sh` is byte-identical to a committed blob-hash
#        fixture (WP 1-15 AC G). Re-pinned at CDT-609 when the M14(b) step-6
#        disagree branch became the all-pass pass-with-note branch.
#   g7 — the SPEC-033 M14(b) block, extracted by its `(b)`..`(c)` markers, is
#        byte-equal to a committed golden (WP 1-15
#        AC G). Re-pinned at CDT-609 for the step-6 pass-with-note rule. The
#        M14(d) golden (g4) is unchanged.
#
# WP 1-16 AC F (SPEC-033 M14(g) finder recipe): g8-g10, a6-a7.
#   g8 — `append-card.sh` blob pin (`assert_blob_hash`, shared with g6).
#        Re-pinned at WP 5-03 when rationale and grading_reason gained the
#        1000-character cap. A later byte change still fails the pin.
#   g9 — `ship-gate-council.md` §5, extracted by its `## 5.`/`## 6.` markers,
#        is byte-equal to a committed golden extracted from `38bc739`.
#   g10 — `skills/council/engine.sh` holds `M14_VERIFY_TOOL_BUDGET=8` and
#        `INVESTIGATOR_TOOL_BUDGET=5`.
#   g11 (CDT-574-C6) — `ship-gate-council.md` §4b, located by its heading, holds
#        the split-pass merged-meta recipe: the `Council report:` identification,
#        the no-glob rule, the per-key merge rules, the conflict rule, the
#        partial-sidecar ban, the any-run `self-verified` rule, the
#        byte-identical-mapper clause, and the `dRPDwyJo` worked example.
#        g11b asserts every `ship-gate-verdict.sh --meta` call takes exactly one
#        `--meta` argument (SPEC-033 M14(i): merge first, then one call).
#   g12 (CDT-667 / SPEC-033 M9b, mirrors SPEC-039 M43) — §6 card #2 mirrors the
#        run's frozen budget: the freeze-read conditions (latest `plan-approve`
#        card, non-null nested `budget.{tier,source,signals}`, `actor` not
#        `advisor`), the process-local `AUTOPILOT_BUDGET_META` channel,
#        `budget-check.sh` argc=4 on the copied caps, the
#        MUST-NOT-re-derive-from-env rule, and the §3f Path-3 argc-2 fallback.
#        One bite per needle, plus executable freeze-mirror checks (g12c-g12f)
#        on a fixture ledger seeded through the real writer.
#   g13 (CDT-818 rework) — the merge-base probe has one implementation:
#        `skills/autopilot/merge-base-range.sh`. Executable resolve / fail-closed
#        checks, plus §3a + §4c call the script and the doc keeps no probe copy.
#   a6 — SPEC-033 has a dated 2026-09-28 WP 1-16 row naming M14(g), M14(j),
#        the no-elision rule and the judge caps ("can only lower a
#        confidence"); SPEC-013 has a dated 2026-09-28 WP 1-16 row.
#   a7 — ship-gate-council.md §3b names "finder recipe" and M14(g), and does
#        not hold "RECIPE STEP" (no restatement of the recipe's own steps).
#
# Also covers AC A (a1-a5): SPEC-033 Version History names the review report;
# ship-gate-council.md intro (marker-located) names the mapper and "not a
# render helper";
# it cites M14(b)/(i) and does not restate M14(b)'s worst-order string or
# "lowest confidence".
# a5 (WP 1-15 AC A/G): SPEC-033 names WP 1-15, M14(a) and M14(g) in a dated
# row; ship-gate-council.md cites M14(g) with no grammar restatement, no
# metacharacter list, and no `run-all-tests.sh` mention.
#
# Also covers the M14(g) Writers (w1-w4): 06-design.md, 04-kickoff.md,
# 10-qa.md, kickoff/SKILL.md each cite M14(g) and `## Acceptance criteria`.
# w5-w7 (WP 1-15 AC L): 04-kickoff.md and 06-design.md ask writers for a
# per-AC `Verify:` continuation; 10-qa.md reports `verify: null` ACs and
# Verify files that do not call `hermetic_init`.
#
# Every check also runs a bite test: the same check against a mutated temp
# copy of the file it reads, asserting the check FAILS on the mutation.
#
# Machine-check: bash skills/autopilot/test-ship-gate-guardrails.sh (exit 0, all PASS)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)

source "$ROOT/tests/lib/skip.sh"
source "$ROOT/tests/lib/hermetic.sh"
source "$ROOT/tests/lib/text.sh"

SPEC="$ROOT/specs/core/SPEC-033-autopilot-policy.md"
SG="$SCRIPT_DIR/ship-gate-council.md"
GOLDEN="$SCRIPT_DIR/fixtures/ship-gate-guardrails/m14d.golden.md"
GOLDEN_M14B="$SCRIPT_DIR/fixtures/ship-gate-guardrails/m14b.golden.md"
VERDICT_SH="$SCRIPT_DIR/ship-gate-verdict.sh"
VERDICT_BLOB="$SCRIPT_DIR/fixtures/ship-gate-guardrails/ship-gate-verdict.blob"
APPEND_CARD_SH="$SCRIPT_DIR/append-card.sh"
APPEND_CARD_BLOB="$SCRIPT_DIR/fixtures/ship-gate-guardrails/append-card.blob"
READ_CARDS_SH="$SCRIPT_DIR/read-cards.sh"
BUDGET_CHECK_SH="$SCRIPT_DIR/budget-check.sh"
GOLDEN_SGC_S5="$SCRIPT_DIR/fixtures/ship-gate-guardrails/sgc-s5.golden.md"
ENGINE_SH="$ROOT/skills/council/engine.sh"
SPEC013="$ROOT/specs/core/SPEC-013-adversarial-council-tribunal.md"
W1="$ROOT/skills/orchestrate/steps/06-design.md"
W2="$ROOT/skills/orchestrate/steps/04-kickoff.md"
W3="$ROOT/skills/orchestrate/steps/10-qa.md"
W4="$ROOT/skills/kickoff/SKILL.md"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

hermetic_init

TMP=$(mktemp -d "${TMPDIR:-/tmp}/ship-gate-guardrails-test.XXXXXX")
cleanup() { rm -rf "$TMP"; hermetic_cleanup; }
trap cleanup EXIT

for f in "$SPEC" "$SG" "$GOLDEN" "$GOLDEN_M14B" "$VERDICT_SH" "$VERDICT_BLOB" "$APPEND_CARD_SH" "$APPEND_CARD_BLOB" "$READ_CARDS_SH" "$BUDGET_CHECK_SH" "$GOLDEN_SGC_S5" "$ENGINE_SH" "$SPEC013" "$W1" "$W2" "$W3" "$W4"; do
  if [ ! -f "$f" ]; then
    echo "FAIL: fixture/source file missing: $f" >&2
    exit 1
  fi
done


# remove_all_substr <src> <dst> <substring>
# Removes EVERY occurrence of a literal substring across the whole file
# (used for bite tests where the target phrase repeats).
remove_all_substr() {
  local src=$1 dst=$2 s=$3
  awk -v s="$s" '
    {
      line = $0
      out = ""
      while ((i = index(line, s)) > 0) {
        out = out substr(line, 1, i - 1)
        line = substr(line, i + length(s))
      }
      print out line
    }
  ' "$src" > "$dst"
}

# extract_m14d <spec-file>  -- the M14(d) block, (d) line up to (not
# including) the (e) line. Command substitution strips the trailing blank
# line the awk print emits for the blank line just before (e).
extract_m14d() {
  awk '
    /^  - \*\*\(d\) Degraded-run rule/ { grab = 1 }
    grab && /^  - \*\*\(e\)/ { exit }
    grab { print }
  ' "$1"
}

# extract_m14b <spec-file>  -- the M14(b) block, (b) line up to (not
# including) the (c) line (WP 1-15 AC G). Same marker-located, no-fixed-
# line-number style as extract_m14d.
extract_m14b() {
  awk '
    /^  - \*\*\(b\) Per-AC aggregation/ { grab = 1 }
    grab && /^  - \*\*\(c\)/ { exit }
    grab { print }
  ' "$1"
}

# find_m14d_self_verified_line <spec-file>  -- the line number, within
# <spec-file>, of the first line inside the (d)..(e) range (the same
# markers extract_m14d uses) that holds "self-verified". Empty if none.
# No fixed line number: it still works after lines are inserted above the
# block (AC K).
find_m14d_self_verified_line() {
  awk '
    /^  - \*\*\(d\) Degraded-run rule/ { grab = 1 }
    grab && /^  - \*\*\(e\)/ { exit }
    grab && /self-verified/ { print NR; exit }
  ' "$1"
}

# mutate_m14d_self_verified <src> <dst>  -- writes <src> to <dst>, with the
# word at the marker-located self-verified line (find_m14d_self_verified_line)
# altered. A no-op copy if the marker line is not found, so the caller's
# byte-compare still runs (and fails on a missing block, rather than a
# silently-unmutated one).
mutate_m14d_self_verified() {
  local src=$1 dst=$2 ln
  ln=$(find_m14d_self_verified_line "$src") || ln=""
  if [ -z "$ln" ]; then
    cp -- "$src" "$dst" || return 1
    return 0
  fi
  sed -e "${ln}s/self-verified/altered-verified/" "$src" > "$dst" || return 1
}


# assert_blob_hash <file> <blob-fixture> <label> — hashes <file> with
# `git hash-object` and compares it to the committed blob-hash text in
# <blob-fixture>. Also runs the bite test: hashes a copy of <file> with one
# appended byte and confirms that mutated hash diverges from the fixture.
# pass()/fail() as with every other check in this suite. Shared by g6
# (ship-gate-verdict.sh) and g8 (append-card.sh) — WP 1-16 T3 extract,
# replacing two near-identical inline blocks (TL review M6).
assert_blob_hash() {
  local file=$1 blob_fixture=$2 label=$3
  local hash fixture_hash mutfile mut_hash
  hash=$(git -C "$ROOT" hash-object "$file" 2>/dev/null) || hash=""
  fixture_hash=$(cat "$blob_fixture")
  if [ -n "$hash" ] && [ "$hash" = "$fixture_hash" ]; then
    pass "$label byte-identical (blob $fixture_hash)"
  else
    fail "$label hash $hash does not match blob $fixture_hash"
  fi

  mutfile=$(mktemp "$TMP/assert-blob-hash-mut.XXXXXX") || { fail "$label-bite could not create a mutation tempfile"; return 1; }
  cp -- "$file" "$mutfile" || { fail "$label-bite could not copy $file"; return 1; }
  printf '# %s-bite mutation\n' "$label" >> "$mutfile" || fail "$label-bite could not append the mutation byte"
  mut_hash=$(git -C "$ROOT" hash-object "$mutfile" 2>/dev/null) || mut_hash=""
  if [ "$mut_hash" = "$fixture_hash" ]; then
    fail "$label-bite mutated copy still matched the blob fixture"
  else
    pass "$label-bite mutated copy diverges from blob fixture -> check would fail"
  fi
}

# extract_sgc_s5 <ship-gate-council.md path> -- the §5 block, from the
# "## 5." heading line up to (not including) the "## 6." heading line.
extract_sgc_s5() {
  awk '
    /^## 5\./ { grab = 1 }
    grab && /^## 6\./ { exit }
    grab { print }
  ' "$1"
}

# extract_sgc_3b <ship-gate-council.md path> -- the §3b block ("### 3b."
# heading up to, not including, the next "## " top-level heading).
extract_sgc_3b() {
  awk '
    /^### 3b\./ { grab = 1 }
    grab && /^## / { exit }
    grab { print }
  ' "$1"
}

# extract_sgc_3a <ship-gate-council.md path> -- the §3a block ("### 3a."
# heading up to, not including, the "### 3b." heading).
extract_sgc_3a() {
  awk '
    /^### 3a\./ { grab = 1 }
    grab && /^### 3b\./ { exit }
    grab { print }
  ' "$1"
}

# extract_sgc_4c <ship-gate-council.md path> -- the §4c block ("### 4c."
# heading up to, not including, the "## 5." heading).
extract_sgc_4c() {
  awk '
    /^### 4c\./ { grab = 1 }
    grab && /^## 5\./ { exit }
    grab { print }
  ' "$1"
}

# extract_sgc_mapper <ship-gate-council.md path> -- the two intro blockquote
# lines that cite the mapper: the line holding `ship-gate-verdict.sh` plus
# the following line, located by marker (first hit before the first "## "
# heading), not a fixed line number (WP 1-15 defect class: no hardcoded
# line numbers).
extract_sgc_mapper() {
  awk '
    /^## / { exit }
    /ship-gate-verdict\.sh/ { print; getline; print; exit }
  ' "$1"
}

# =============================================================================
# g1 — M14 fires once per attempt, with exactly two cards.
# =============================================================================
G1_SPEC_A="MUST run **exactly one** adversarial council pass"
G1_SPEC_B="**exactly once** per ship-choice attempt"
G1_SPEC_C="attempt therefore records **exactly two**"
G1_SG_A="It fires **exactly once** per ship-choice attempt"
G1_SG_B="reaches the firing condition records **exactly two**"

if has "$SPEC" "$G1_SPEC_A" && has "$SPEC" "$G1_SPEC_B" && has "$SPEC" "$G1_SPEC_C"; then
  pass "g1 SPEC-033: fires once, exactly two cards"
else
  fail "g1 SPEC-033: fires once, exactly two cards — phrase missing"
fi
remove_line_substr "$SPEC" "$TMP/g1-spec-mut.md" "$G1_SPEC_A"
if has "$TMP/g1-spec-mut.md" "$G1_SPEC_A"; then
  fail "g1-bite SPEC-033 mutation did not remove the phrase"
else
  pass "g1-bite SPEC-033 mutation removes 'exactly one' phrase -> check would fail"
fi

if has "$SG" "$G1_SG_A" && has "$SG" "$G1_SG_B"; then
  pass "g1 ship-gate-council.md: fires once, exactly two cards"
else
  fail "g1 ship-gate-council.md: fires once, exactly two cards — phrase missing"
fi
remove_line_substr "$SG" "$TMP/g1-sg-mut.md" "$G1_SG_A"
if has "$TMP/g1-sg-mut.md" "$G1_SG_A"; then
  fail "g1-bite ship-gate-council.md mutation did not remove the phrase"
else
  pass "g1-bite ship-gate-council.md mutation removes 'fires exactly once' -> check would fail"
fi

# =============================================================================
# g2 — BC7 is reused; no ninth BC is added.
# =============================================================================
G2_SPEC_A="MUST NOT introduce a 9th blocking"
G2_SPEC_B="The council pass **reuses BC7** with an alternate"
G2_SG_A="This adds **no** ninth blocking condition"
G2_SG_B="this pass **reuses"

if has "$SPEC" "$G2_SPEC_A" && has "$SPEC" "$G2_SPEC_B"; then
  pass "g2 SPEC-033: BC7 reused, no ninth BC"
else
  fail "g2 SPEC-033: BC7 reused, no ninth BC — phrase missing"
fi
remove_line_substr "$SPEC" "$TMP/g2-spec-mut.md" "$G2_SPEC_A"
if has "$TMP/g2-spec-mut.md" "$G2_SPEC_A"; then
  fail "g2-bite SPEC-033 mutation did not remove the phrase"
else
  pass "g2-bite SPEC-033 mutation removes '9th blocking' -> check would fail"
fi

if has "$SG" "$G2_SG_A" && has "$SG" "$G2_SG_B"; then
  pass "g2 ship-gate-council.md: BC7 reused, no ninth BC"
else
  fail "g2 ship-gate-council.md: BC7 reused, no ninth BC — phrase missing"
fi
remove_line_substr "$SG" "$TMP/g2-sg-mut.md" "$G2_SG_A"
if has "$TMP/g2-sg-mut.md" "$G2_SG_A"; then
  fail "g2-bite ship-gate-council.md mutation did not remove the phrase"
else
  pass "g2-bite ship-gate-council.md mutation removes 'no ninth blocking' -> check would fail"
fi

# =============================================================================
# g3 — no auto-clear, no self-answer past BC7, no auto re-run.
# =============================================================================
G3_SPEC_A="self-answer it, auto-re-run the council at \`full\`, or otherwise proceed"
G3_SPEC_B="no auto-clear, no self-answer past BC7 and no auto re-run"
G3_SG_A="autopilot MUST NOT self-answer it, auto-re-run the council at \`full\`, or"
G3_SG_B="never by auto-clearing BC7"

if has "$SPEC" "$G3_SPEC_A" && has "$SPEC" "$G3_SPEC_B"; then
  pass "g3 SPEC-033: no auto-clear / no self-answer past BC7 / no auto re-run"
else
  fail "g3 SPEC-033: no auto-clear / no self-answer past BC7 / no auto re-run — phrase missing"
fi
remove_line_substr "$SPEC" "$TMP/g3-spec-mut.md" "$G3_SPEC_A"
if has "$TMP/g3-spec-mut.md" "$G3_SPEC_A"; then
  fail "g3-bite SPEC-033 mutation did not remove the phrase"
else
  pass "g3-bite SPEC-033 mutation removes 'auto-re-run' clause -> check would fail"
fi

if has "$SG" "$G3_SG_A" && has "$SG" "$G3_SG_B"; then
  pass "g3 ship-gate-council.md: no auto-clear / no self-answer past BC7 / no auto re-run"
else
  fail "g3 ship-gate-council.md: no auto-clear / no self-answer past BC7 / no auto re-run — phrase missing"
fi
remove_line_substr "$SG" "$TMP/g3-sg-mut.md" "$G3_SG_B"
if has "$TMP/g3-sg-mut.md" "$G3_SG_B"; then
  fail "g3-bite ship-gate-council.md mutation did not remove the phrase"
else
  pass "g3-bite ship-gate-council.md mutation removes 'auto-clearing BC7' -> check would fail"
fi

# =============================================================================
# g4 — the M14(d) degraded rule is unchanged.
# =============================================================================
BLOCK=$(extract_m14d "$SPEC")
if [ -z "$BLOCK" ]; then
  fail "g4 could not extract M14(d) block from SPEC-033"
elif diff <(printf '%s\n' "$BLOCK") "$GOLDEN" >/dev/null 2>&1; then
  pass "g4 SPEC-033 M14(d) block byte-equal to committed golden (base 1898468)"
else
  fail "g4 SPEC-033 M14(d) block differs from golden"
fi
# Bite: mutate one word inside the live spec's (d) block, located by the
# (d)..(e) markers (find_m14d_self_verified_line), not a fixed line number.
mutate_m14d_self_verified "$SPEC" "$TMP/g4-spec-mut.md" || fail "g4-bite could not build mutated copy"
MUT_BLOCK=$(extract_m14d "$TMP/g4-spec-mut.md")
if diff <(printf '%s\n' "$MUT_BLOCK") "$GOLDEN" >/dev/null 2>&1; then
  fail "g4-bite mutated M14(d) block still matched the golden"
else
  pass "g4-bite mutated M14(d) block diverges from golden -> byte-compare would fail"
fi

# g4-bite2: insert one line at the top of a copy of the live spec, confirm
# the marker-located extract still finds the (unmutated) block byte-equal to
# the golden, then confirm the same marker-located mutation still diverges.
# Proves the marker location survives a shifted line count (AC K).
{ printf '%s\n' '<!-- g4-bite2: inserted line -->'; cat -- "$SPEC"; } > "$TMP/g4-bite2-base.md" || fail "g4-bite2 could not build inserted-line copy"
BASE_BLOCK2=$(extract_m14d "$TMP/g4-bite2-base.md")
if diff <(printf '%s\n' "$BASE_BLOCK2") "$GOLDEN" >/dev/null 2>&1; then
  pass "g4-bite2 marker-located extract still matches golden after a line is inserted above the block"
else
  fail "g4-bite2 marker-located extract diverges from golden after a line is inserted above the block"
fi
mutate_m14d_self_verified "$TMP/g4-bite2-base.md" "$TMP/g4-bite2-mut.md" || fail "g4-bite2 could not build mutated copy"
MUT_BLOCK2=$(extract_m14d "$TMP/g4-bite2-mut.md")
if diff <(printf '%s\n' "$MUT_BLOCK2") "$GOLDEN" >/dev/null 2>&1; then
  fail "g4-bite2 mutated block (after insertion) still matched the golden"
else
  pass "g4-bite2 mutated block (after insertion) diverges from golden -> byte-compare would fail"
fi

G4_SG_A="regardless of that self-verified run's own reported confidence"
G4_SG_B="\`decision = halt\`, \`blocking_condition = 7\`, \`bump = null\`, \`confidence = 0\` —"
if has "$SG" "$G4_SG_A" && has "$SG" "$G4_SG_B"; then
  pass "g4 ship-gate-council.md §5: keeps 'regardless of ... confidence' + 'confidence = 0'"
else
  fail "g4 ship-gate-council.md §5: missing degraded-rule phrase"
fi
remove_line_substr "$SG" "$TMP/g4-sg-mut.md" "$G4_SG_A"
if has "$TMP/g4-sg-mut.md" "$G4_SG_A"; then
  fail "g4-bite ship-gate-council.md mutation did not remove the phrase"
else
  pass "g4-bite ship-gate-council.md mutation removes 'regardless of ...' -> check would fail"
fi

# =============================================================================
# g5 — `--council-tier` is the sole flag.
# =============================================================================
G5_SPEC_A="The **sole** permitted flag is"
G5_SG_A="is the **sole** flag M14(a) permits"

if has "$SPEC" "$G5_SPEC_A"; then
  pass "g5 SPEC-033: --council-tier is the sole permitted flag"
else
  fail "g5 SPEC-033: sole-permitted-flag phrase missing"
fi
remove_line_substr "$SPEC" "$TMP/g5-spec-mut.md" "$G5_SPEC_A"
if has "$TMP/g5-spec-mut.md" "$G5_SPEC_A"; then
  fail "g5-bite SPEC-033 mutation did not remove the phrase"
else
  pass "g5-bite SPEC-033 mutation removes 'sole permitted flag' -> check would fail"
fi

if has "$SG" "$G5_SG_A"; then
  pass "g5 ship-gate-council.md: --council-tier is the sole flag (prose)"
else
  fail "g5 ship-gate-council.md: sole-flag phrase missing"
fi
remove_line_substr "$SG" "$TMP/g5-sg-mut.md" "$G5_SG_A"
if has "$TMP/g5-sg-mut.md" "$G5_SG_A"; then
  fail "g5-bite ship-gate-council.md mutation did not remove the phrase"
else
  pass "g5-bite ship-gate-council.md mutation removes 'sole flag' -> check would fail"
fi

# g5b — the §3b `/council` invocation line itself carries no other `--` flag
# outside the quoted claim string.
INVOKE_LINE=$(grep '^/council "' "$SG" || true)
if [ -z "$INVOKE_LINE" ]; then
  fail "g5b could not find the §3b /council invocation line"
else
  # Strip the quoted claim (no embedded double-quotes in that text), then
  # count '--' occurrences in what remains.
  REMAINDER=$(printf '%s' "$INVOKE_LINE" | sed -E 's/^\/council "[^"]*" //')
  N_FLAGS=$(printf '%s' "$REMAINDER" | grep -o -- '--[A-Za-z-]*' | wc -l | tr -d ' ')
  if [ "$N_FLAGS" -eq 1 ] && grep -q -- '^--council-tier=' <<<"$REMAINDER"; then
    pass "g5b §3b invocation line: exactly one flag, --council-tier=<tier>"
  else
    fail "g5b §3b invocation line: expected sole --council-tier flag, got '$REMAINDER'"
  fi
fi
# Bite: append a second flag to a mutated copy and confirm the check fails.
sed -E 's#(--council-tier=<tier>)$#\1 --plan=<x>#' "$SG" > "$TMP/g5b-sg-mut.md"
MUT_LINE=$(grep '^/council "' "$TMP/g5b-sg-mut.md" || true)
MUT_REMAINDER=$(printf '%s' "$MUT_LINE" | sed -E 's/^\/council "[^"]*" //')
MUT_N=$(printf '%s' "$MUT_REMAINDER" | grep -o -- '--[A-Za-z-]*' | wc -l | tr -d ' ')
if [ "$MUT_N" -eq 1 ]; then
  fail "g5b-bite mutated invocation line still counted as one flag"
else
  pass "g5b-bite mutated invocation line (extra --plan flag) -> check would fail"
fi

# =============================================================================
# AC A — revision row names the review report; procedure names the mapper,
# cites M14(b)/(i), and does not restate M14(b).
# =============================================================================
ROW=$(grep '| 2026-09-26 |' "$SPEC" | grep 'WP 1-14' || true)
if [ -n "$ROW" ] && grep -q -- '\.claude/council/' <<<"$ROW"; then
  pass "a1 SPEC-033 Version History: WP 1-14 row names a .claude/council/ report"
else
  fail "a1 SPEC-033 Version History: WP 1-14 row missing or no .claude/council/ report path"
fi
sed -E 's#\.claude/council/[^`; ]*#REDACTED#' "$SPEC" > "$TMP/a1-spec-mut.md"
MUT_ROW=$(grep '| 2026-09-26 |' "$TMP/a1-spec-mut.md" | grep 'WP 1-14' || true)
if grep -q -- '\.claude/council/' <<<"$MUT_ROW"; then
  fail "a1-bite mutation did not remove the report path"
else
  pass "a1-bite mutated row loses .claude/council/ path -> check would fail"
fi

SG_MAPPER=$(extract_sgc_mapper "$SG")
MAPPER_LINE1=$(sed -n '1p' <<< "$SG_MAPPER")
MAPPER_LINE2=$(sed -n '2p' <<< "$SG_MAPPER")
if grep -q 'ship-gate-verdict\.sh' <<< "$MAPPER_LINE1" \
  && grep -q 'not a render helper' <<< "$MAPPER_LINE2"; then
  pass "a2 ship-gate-council.md intro cites the mapper + 'not a render helper' (marker-located)"
else
  fail "a2 ship-gate-council.md mapper citation missing or 'not a render helper' line absent"
fi
remove_line_substr "$SG" "$TMP/a2-sg-mut.md" "not a render helper"
MUT_MAPPER_LINE2=$(sed -n '2p' <<< "$(extract_sgc_mapper "$TMP/a2-sg-mut.md")")
if grep -q 'not a render helper' <<< "$MUT_MAPPER_LINE2"; then
  fail "a2-bite mutation did not remove 'not a render helper'"
else
  pass "a2-bite mutated mapper tail loses 'not a render helper' -> check would fail"
fi

# a2-bite2: one line inserted above the intro must not shift the marker-
# located citation (same shift-proofing as g4-bite2, AC K).
{ printf '%s\n' '<!-- a2-bite2: inserted line -->'; cat -- "$SG"; } > "$TMP/a2-bite2-base.md" || fail "a2-bite2 could not build inserted-line copy"
SHIFTED_MAPPER=$(extract_sgc_mapper "$TMP/a2-bite2-base.md")
if [ "$SHIFTED_MAPPER" = "$SG_MAPPER" ]; then
  pass "a2-bite2 marker-located mapper citation is byte-equal after one inserted line"
else
  fail "a2-bite2 mapper citation shifted after one inserted line"
fi

if has "$SG" "M14(b)" && has "$SG" "M14(i)"; then
  pass "a3 ship-gate-council.md cites M14(b) and M14(i)"
else
  fail "a3 ship-gate-council.md missing M14(b) or M14(i) citation"
fi

if has "$SG" "FABRICATED\`, \`CONTRADICTED\`, \`UNVERIFIED\`" || has "$SG" "lowest confidence"; then
  fail "a4 ship-gate-council.md restates M14(b)'s worst-order string or 'lowest confidence'"
else
  pass "a4 ship-gate-council.md does not restate M14(b) (no worst-order string, no 'lowest confidence')"
fi
# Bite: inject the forbidden restatement and confirm the check now fails.
printf '%s\nFABRICATED`, `CONTRADICTED`, `UNVERIFIED` is the worst order.\n' "$(cat "$SG")" > "$TMP/a4-sg-mut.md"
if has "$TMP/a4-sg-mut.md" "FABRICATED\`, \`CONTRADICTED\`, \`UNVERIFIED\`"; then
  pass "a4-bite injected restatement is detected -> check would fail"
else
  fail "a4-bite injected restatement was not detected"
fi

# =============================================================================
# Writers — 06-design.md, 04-kickoff.md, 10-qa.md, kickoff/SKILL.md each cite
# M14(g) and `## Acceptance criteria`.
# =============================================================================
i=0
for wf in "$W1" "$W2" "$W3" "$W4"; do
  i=$((i + 1))
  name=$(basename "$(dirname "$wf")")/$(basename "$wf")
  if has "$wf" "M14(g)" && has "$wf" '## Acceptance criteria'; then
    pass "w$i $name cites M14(g) and '## Acceptance criteria'"
  else
    fail "w$i $name missing M14(g) or '## Acceptance criteria' citation"
  fi
  remove_all_substr "$wf" "$TMP/w$i-mut.md" "M14(g)"
  if has "$TMP/w$i-mut.md" "M14(g)"; then
    fail "w$i-bite mutation did not remove the M14(g) citation"
  else
    pass "w$i-bite $name mutation removes M14(g) -> check would fail"
  fi
done

# =============================================================================
# w5/w6 — Step 4 (04-kickoff.md) and Step 6 (06-design.md) ask writers to add
# a `Verify:` continuation per technical AC (SPEC-033 M14(g), WP 1-15 AC L).
# =============================================================================
VERIFY_ASK='`Verify: bash <test file>` continuation'

if has "$W2" "$VERIFY_ASK" && has "$W2" "M14(g)"; then
  pass "w5 04-kickoff.md: asks writers for a Verify: continuation, cites M14(g)"
else
  fail "w5 04-kickoff.md: missing the Verify: continuation ask or M14(g) citation"
fi
remove_line_substr "$W2" "$TMP/w5-mut.md" "$VERIFY_ASK"
if has "$TMP/w5-mut.md" "$VERIFY_ASK"; then
  fail "w5-bite mutation did not remove the Verify: continuation ask"
else
  pass "w5-bite 04-kickoff.md mutation removes the Verify: ask -> check would fail"
fi

if has "$W1" "$VERIFY_ASK" && has "$W1" "M14(g)"; then
  pass "w6 06-design.md: asks writers for a Verify: continuation, cites M14(g)"
else
  fail "w6 06-design.md: missing the Verify: continuation ask or M14(g) citation"
fi
remove_line_substr "$W1" "$TMP/w6-mut.md" "$VERIFY_ASK"
if has "$TMP/w6-mut.md" "$VERIFY_ASK"; then
  fail "w6-bite mutation did not remove the Verify: continuation ask"
else
  pass "w6-bite 06-design.md mutation removes the Verify: ask -> check would fail"
fi

# =============================================================================
# w7 — Step 10b (10-qa.md) reports ACs with `verify: null` and Verify files
# missing `hermetic_init` (SPEC-033 M14(g), WP 1-15 AC L).
# =============================================================================
W7_REPORT='`verify: null` in `$SPLIT_JSON`, and each Verify'
W7_HERMETIC='does not call `hermetic_init`, as a report line'

if has "$W3" "$W7_REPORT" && has "$W3" "$W7_HERMETIC" && has "$W3" "M14(g)"; then
  pass "w7 10-qa.md: reports verify:null ACs and non-hermetic Verify files, cites M14(g)"
else
  fail "w7 10-qa.md: missing the verify:null/hermetic_init report line or M14(g) citation"
fi
remove_line_substr "$W3" "$TMP/w7-mut.md" "$W7_HERMETIC"
if has "$TMP/w7-mut.md" "$W7_HERMETIC"; then
  fail "w7-bite mutation did not remove the hermetic_init report clause"
else
  pass "w7-bite 10-qa.md mutation removes 'hermetic_init' report clause -> check would fail"
fi

W7_CASE11='m14-ac-split: case 11:'
W7_DISAMBIG='case 10 and case 11 exit 8'

if has "$W3" "$W7_CASE11" && has "$W3" "$W7_DISAMBIG"; then
  pass "w7 10-qa.md: case 11 picked out by its stderr line, not by rc alone"
else
  fail "w7 10-qa.md: missing the case-11 stderr-line disambiguation from case 10"
fi
remove_line_substr "$W3" "$TMP/w7-case11-mut.md" "$W7_CASE11"
if has "$TMP/w7-case11-mut.md" "$W7_CASE11"; then
  fail "w7-bite mutation did not remove the case-11 stderr-line prefix"
else
  pass "w7-bite 10-qa.md mutation removes the case-11 stderr-line prefix -> check would fail"
fi

# =============================================================================
# a5 (WP 1-15 AC A/G) — SPEC-033 names WP 1-15, M14(a) and M14(g) in a dated
# row; ship-gate-council.md cites M14(g) with no grammar restatement, no
# metacharacter list, and no `run-all-tests.sh` mention.
# =============================================================================
ROW2=$(grep '| 2026-09-27 |' "$SPEC" | grep 'WP 1-15' || true)
if [ -n "$ROW2" ] && grep -q 'M14(a)' <<<"$ROW2" && grep -q 'M14(g)' <<<"$ROW2"; then
  pass "a5 SPEC-033: dated row names WP 1-15, M14(a) and M14(g)"
else
  fail "a5 SPEC-033: WP 1-15 row missing or missing M14(a)/M14(g) citation"
fi
remove_all_substr "$SPEC" "$TMP/a5-spec-mut.md" "M14(g)"
MUT_ROW2=$(grep '| 2026-09-27 |' "$TMP/a5-spec-mut.md" | grep 'WP 1-15' || true)
if grep -q 'M14(g)' <<<"$MUT_ROW2"; then
  fail "a5-bite mutation did not remove the M14(g) citation from the row"
else
  pass "a5-bite mutated row loses M14(g) -> check would fail"
fi

if has "$SG" "M14(g)" && ! has "$SG" "run-all-tests.sh" && ! has "$SG" "A-Z a-z 0-9"; then
  pass "a5 ship-gate-council.md: cites M14(g), no run-all-tests.sh, no metacharacter list"
else
  fail "a5 ship-gate-council.md: missing M14(g) citation, or holds run-all-tests.sh / a metacharacter list"
fi
printf '%s\nrun-all-tests.sh\n' "$(cat "$SG")" > "$TMP/a5-sg-mut.md"
if has "$TMP/a5-sg-mut.md" "run-all-tests.sh"; then
  pass "a5-bite injected 'run-all-tests.sh' mention is detected -> check would fail"
else
  fail "a5-bite injected 'run-all-tests.sh' mention was not detected"
fi


# =============================================================================
# g6 (WP 1-15 AC G) — ship-gate-verdict.sh is byte-identical to the pinned
# blob (re-pinned at CDT-609 for the M14(b) step-6 pass-with-note branch;
# re-pinned at CDT-818 for the optional --deferred deferred-claim audit:
# SPEC-013 § CDT-818 AC3 — only VERIFIED clears a deferred claim, everything
# else halts BC7 at confidence 0; the M14(b)/(d)/(i) paths and every existing
# output shape are unchanged).
# =============================================================================
assert_blob_hash "$VERDICT_SH" "$VERDICT_BLOB" "g6 ship-gate-verdict.sh"

# =============================================================================
# g7 (WP 1-15 AC G) — SPEC-033 M14(b) block, extracted by its (b)..(c)
# markers, is byte-equal to the committed golden (re-pinned at CDT-609 for the
# step-6 pass-with-note rule). The
# M14(d) golden (g4, above) is unchanged.
# =============================================================================
BLOCK_B=$(extract_m14b "$SPEC")
if [ -z "$BLOCK_B" ]; then
  fail "g7 could not extract M14(b) block from SPEC-033"
elif diff <(printf '%s\n' "$BLOCK_B") "$GOLDEN_M14B" >/dev/null 2>&1; then
  pass "g7 SPEC-033 M14(b) block byte-equal to committed golden (re-pinned CDT-609)"
else
  fail "g7 SPEC-033 M14(b) block differs from golden"
fi
# Bite: mutate one word inside the live spec's (b) block via the same
# literal-substring technique the other checks use, located by grepping for
# a phrase unique to the (b) block.
remove_line_substr "$SPEC" "$TMP/g7-spec-mut.md" "Confidence is the minimum"
MUT_BLOCK_B=$(extract_m14b "$TMP/g7-spec-mut.md")
if diff <(printf '%s\n' "$MUT_BLOCK_B") "$GOLDEN_M14B" >/dev/null 2>&1; then
  fail "g7-bite mutated M14(b) block still matched the golden"
else
  pass "g7-bite mutated M14(b) block diverges from golden -> byte-compare would fail"
fi

# =============================================================================
# g8 (WP 1-16 AC F) — append-card.sh blob pin. Re-pinned at WP 5-03 for the 1000-character cap; re-pinned at CDT-565 for --advisor-json (SPEC-039 M30); re-pinned at CDT-589-C3 for the trigger-d M30 shape (auth-relevant|not-auth-relevant rulings, trigger d); re-pinned at CDT-589-C5 for the trigger-a M24 vocabulary (halt-stands|mis-fire rulings on the BC1 mis-fire clear card); re-pinned at CDT-721-C3 for the nested budget.waited_s key (the process-local AUTOPILOT_WAITED_S snapshot, SPEC-033 M13/M9a); re-pinned at CDT-815 for the decided_by enum widening to auto|user|operator (SPEC-033 M13/AC1 — guard text + header note only; key order, argc, and every cross-field invariant are unchanged); re-pinned at CDT-812 for the ship-choice rework decision (SPEC-033 § ship-choice — an additive non-terminal decision with a ship-choice-only guard; key order, argc, and every cross-field invariant are unchanged); re-pinned at CDT-854 for the `--correction-seq` link flag (SPEC-044 ### CDT-854 AC1 — the 20th key `correction_seq`, the flag's argv arm, and the operator/claude-opus-driver provenance guard; every pre-existing cross-field invariant is unchanged); re-pinned at CDT-854 r2 for the link's scope (review 3: `--correction-seq` on a card carrying neither operator stamp is a 64, and an empty value 64s in both argv forms — `--correction-seq ""` and `--correction-seq=`; key order, argc, and every pre-existing invariant are unchanged); re-pinned at CDT-871 for the `rework` gate rule (SPEC-056 ### CDT-871 AC4: the verdict is legal on every gate, so the Chief's Answer box can record a rework at the gate its halt asked at; key order, argc, schema_version 1, the gate enum, and the link law are unchanged).
# =============================================================================
assert_blob_hash "$APPEND_CARD_SH" "$APPEND_CARD_BLOB" "g8 append-card.sh"
# =============================================================================
# g9 (WP 1-16 AC F) — ship-gate-council.md §5, extracted by its "## 5." /
# "## 6." markers, is byte-equal to a committed golden extracted from
# 38bc739 (the recipe citation lands after §3b; §5 stays untouched). Uses
# `cmp` on files, not a `$(...)`/diff round-trip, so a trailing-newline-only
# change in §5 is still caught (TL review L5).
# =============================================================================
extract_sgc_s5 "$SG" > "$TMP/g9-live-s5.md"
if [ ! -s "$TMP/g9-live-s5.md" ]; then
  fail "g9 could not extract §5 block from ship-gate-council.md"
elif cmp -s "$TMP/g9-live-s5.md" "$GOLDEN_SGC_S5"; then
  pass "g9 ship-gate-council.md §5 byte-equal to committed golden (base 38bc739)"
else
  fail "g9 ship-gate-council.md §5 differs from golden"
fi
# Bite: mutate one word inside the live §5 block and confirm it diverges.
remove_line_substr "$SG" "$TMP/g9-sg-mut.md" "regardless of that self-verified run's own reported confidence"
extract_sgc_s5 "$TMP/g9-sg-mut.md" > "$TMP/g9-mut-s5.md"
if cmp -s "$TMP/g9-mut-s5.md" "$GOLDEN_SGC_S5"; then
  fail "g9-bite mutated §5 block still matched the golden"
else
  pass "g9-bite mutated §5 block diverges from golden -> byte-compare would fail"
fi

# g9c-bite — a trailing-newline-only change to §5 (no word mutation) MUST
# also diverge under `cmp`, proving L5's fix actually bites (a `diff
# <(printf '%s\n' ...)` round-trip would silently swallow this one).
{ cat -- "$GOLDEN_SGC_S5"; printf '\n'; } > "$TMP/g9c-trailing-nl.md"
if cmp -s "$TMP/g9c-trailing-nl.md" "$GOLDEN_SGC_S5"; then
  fail "g9c-bite an extra trailing newline still compared equal to the golden"
else
  pass "g9c-bite an extra trailing newline diverges from the golden -> cmp would fail"
fi

# =============================================================================
# g10 (WP 1-16 AC F; CDT-611) — engine.sh holds the M14 tool-budget constants:
# the base verify budget, the CDT-611 scaling pair, and the non-M14 budget.
# =============================================================================
G10_A="readonly M14_VERIFY_TOOL_BUDGET=8"
G10_B="readonly INVESTIGATOR_TOOL_BUDGET=5"
G10_C="readonly M14_VERIFY_BUDGET_PER_EXTRA_AC=2"
G10_D="readonly M14_VERIFY_BUDGET_CEILING=16"

if has "$ENGINE_SH" "$G10_A" && has "$ENGINE_SH" "$G10_B" \
  && has "$ENGINE_SH" "$G10_C" && has "$ENGINE_SH" "$G10_D"; then
  pass "g10 engine.sh: holds the M14 tool-budget constants (8 base, +2/extra AC, ceiling 16, 5 non-M14)"
else
  fail "g10 engine.sh: missing one of the M14 tool-budget constants"
fi
remove_line_substr "$ENGINE_SH" "$TMP/g10-mut.sh" "$G10_A"
if has "$TMP/g10-mut.sh" "$G10_A"; then
  fail "g10-bite mutation did not remove the M14_VERIFY_TOOL_BUDGET constant"
else
  pass "g10-bite mutated engine.sh loses M14_VERIFY_TOOL_BUDGET=8 -> check would fail"
fi

# =============================================================================
# g11 (CDT-574-C6) — ship-gate-council.md carries the split-pass merged-meta
# recipe. §4b is located by its heading (up to the "## 5." heading), never a
# fixed line number. Needles cover AC 1-6 and AC 8; the mapper keeps its
# single-`--meta` signature.
# =============================================================================
extract_sgc_4b() {
  awk '
    /^### 4b\./ { grab = 1 }
    grab && /^## 5\./ { exit }
    grab { print }
  ' "$1"
}

G11_HEAD="merged-meta recipe"
G11_N1="Council report:"
G11_N2="MUST NOT glob"
G11_N3="Dedupe by \`claim_id\`"
G11_N4="MUST NOT be double-counted"
G11_N5="\`verdict_counts\` | Sum each taxonomy key"
G11_N6="MUST NOT pick the higher confidence"
G11_N7="\`--meta\` input"
G11_N8="\`self-verified\` when **any** member is"
G11_N9="byte-identical (WP 1-15 G)"
G11_N10="dRPDwyJo"

extract_sgc_4b "$SG" > "$TMP/g11-live-4b.md"
if [ ! -s "$TMP/g11-live-4b.md" ]; then
  fail "g11 could not extract the §4b merged-meta section from ship-gate-council.md"
elif ! has "$TMP/g11-live-4b.md" "$G11_HEAD"; then
  fail "g11 §4b section is not the merged-meta recipe"
else
  G11_MISSING=""
  for g11_needle in "$G11_N1" "$G11_N2" "$G11_N3" "$G11_N4" "$G11_N5" "$G11_N6" "$G11_N7" "$G11_N8" "$G11_N9" "$G11_N10"; do
    has "$TMP/g11-live-4b.md" "$g11_needle" || G11_MISSING="$G11_MISSING $g11_needle"
  done
  if [ -z "$G11_MISSING" ]; then
    pass "g11 ship-gate-council.md §4b: merged-meta recipe names the report lines, the merge rules, the conflict rule, the partial-sidecar ban, any-run self-verified, the byte-identical mapper, and the dRPDwyJo example"
  else
    fail "g11 ship-gate-council.md §4b merged-meta recipe missing:$G11_MISSING"
  fi
fi

# g11-bite: mutate the extracted section itself. Each needle is removed once from
# the §4b extract and the same needle test re-runs on the mutated copy, so a
# check that passes on a phrase the doc does not actually depend on cannot stand.
g11_i=0
for g11_needle in "$G11_N1" "$G11_N2" "$G11_N3" "$G11_N4" "$G11_N5" "$G11_N6" "$G11_N7" "$G11_N8" "$G11_N9" "$G11_N10"; do
  g11_i=$((g11_i + 1))
  remove_line_substr "$TMP/g11-live-4b.md" "$TMP/g11-bite-$g11_i.md" "$g11_needle"
  if has "$TMP/g11-bite-$g11_i.md" "$g11_needle"; then
    fail "g11-bite mutation did not remove the §4b needle $g11_needle"
  else
    pass "g11-bite §4b loses '$g11_needle' -> check would fail"
  fi
done

# g11b — the mapper signature is unchanged on a split pass: every
# ship-gate-verdict.sh call in the doc takes exactly one --meta argument
# (M14(i): merge first, then one call). Calls are located by the mapper name,
# not a line number.
N_META_FENCES=0
G11B_BAD=""
while IFS= read -r g11b_line; do
  N_META_FENCES=$((N_META_FENCES + 1))
  N_META=$(printf '%s' "$g11b_line" | grep -o -- '--meta' | wc -l | tr -d ' ')
  [ "$N_META" -eq 1 ] || G11B_BAD="$G11B_BAD '$g11b_line'"
done < <(grep 'ship-gate-verdict\.sh --meta' "$SG")
if [ "$N_META_FENCES" -eq 0 ]; then
  fail "g11b could not find a ship-gate-verdict.sh --meta invocation in ship-gate-council.md"
elif [ -z "$G11B_BAD" ]; then
  pass "g11b ship-gate-council.md: all $N_META_FENCES mapper calls take exactly one --meta"
else
  fail "g11b mapper call takes more than one --meta:$G11B_BAD"
fi
# Bite: a second --meta token on the §4b call must fail the count.
sed -E 's#(--meta "\$\{TMPDIR:-/tmp\}/m14-merged-meta\.json")#\1 --meta <second.json>#' "$SG" > "$TMP/g11b-sg-mut.md"
G11B_MUT=$(grep -c -- '--meta .*--meta' "$TMP/g11b-sg-mut.md" || true)
if [ "${G11B_MUT:-0}" -ge 1 ]; then
  pass "g11b-bite mutated doc holds a mapper call with two --meta arguments -> check would fail"
else
  fail "g11b-bite mutation produced no second --meta token"
fi

# =============================================================================
# g12 (CDT-667 / SPEC-033 M9b, mirrors SPEC-039 M43) — card #2's writer mirrors
# the run's FROZEN budget. §6's field-source paragraph must name: the freeze
# read (latest plan-approve card with non-null nested budget.{tier,source,
# signals} and actor not advisor), the process-local AUTOPILOT_BUDGET_META
# channel, budget-check.sh argc=4 on the copied caps, the MUST-NOT-re-derive-
# from-env rule, and the absent-freeze argc-2 fallback (self-answer.md §3f
# Path 3). g12a static needles over the §6 extract, g12b the bite, g12c-g12f
# the executable freeze-mirror family (the CDT-663 t41 pattern: a git-init
# fixture MROOT under the private TMPDIR, seeded through the real writer).
# =============================================================================
extract_sgc_s6() {
  awk '
    /^## 6\./ { grab = 1 }
    grab && /^## 7\./ { exit }
    grab { print }
  ' "$1"
}

G12_HEAD="mirrors the run"
G12_N1="**latest** \`plan-approve\` card"
G12_N2="budget.{tier,source,signals}"
G12_N3="\`actor\` is **not** \`advisor\`"
G12_N4="process-local \`AUTOPILOT_BUDGET_META\`"
G12_N5="argc=4"
G12_N6="MUST NOT re-derive the caps from env"
G12_N7="\`self-answer.md\` §3f **Path 3**"
G12_N8="argc-2"
G12_N9="A breach (exit 6) stays an outcome"
G12_N10="exit 64 aborts the card"

extract_sgc_s6 "$SG" > "$TMP/g12-live-s6.md"
if [ ! -s "$TMP/g12-live-s6.md" ]; then
  fail "g12 could not extract the §6 card-append section from ship-gate-council.md"
elif ! has "$TMP/g12-live-s6.md" "$G12_HEAD"; then
  fail "g12 §6 section is not the frozen-budget mirror rule"
else
  G12_MISSING=""
  for g12_needle in "$G12_N1" "$G12_N2" "$G12_N3" "$G12_N4" "$G12_N5" "$G12_N6" "$G12_N7" "$G12_N8" "$G12_N9" "$G12_N10"; do
    has "$TMP/g12-live-s6.md" "$g12_needle" || G12_MISSING="$G12_MISSING $g12_needle"
  done
  if [ -z "$G12_MISSING" ]; then
    pass "g12 ship-gate-council.md §6: freeze-read conditions, META channel, argc=4, no-env rule, Path-3 argc-2 fallback, exit 6/64 split"
  else
    fail "g12 ship-gate-council.md §6 frozen-budget rule missing:$G12_MISSING"
  fi
fi

# g12-bite: remove each needle once from the §6 extract; the same needle test
# must fail on the mutated copy.
g12_i=0
for g12_needle in "$G12_N1" "$G12_N2" "$G12_N3" "$G12_N4" "$G12_N5" "$G12_N6" "$G12_N7" "$G12_N8" "$G12_N9" "$G12_N10"; do
  g12_i=$((g12_i + 1))
  remove_line_substr "$TMP/g12-live-s6.md" "$TMP/g12-bite-$g12_i.md" "$g12_needle"
  if has "$TMP/g12-bite-$g12_i.md" "$g12_needle"; then
    fail "g12-bite mutation did not remove the §6 needle $g12_needle"
  else
    pass "g12-bite §6 loses '$g12_needle' -> check would fail"
  fi
done

# --- g12c-g12f: executable freeze-mirror family (CDT-663 t41 pattern) --------
# Private fixture MROOT: a git-init repo under the suite TMPDIR, so
# append-card.sh / read-cards.sh resolve $MROOT there and touch nothing in the
# worktree. The ambient caps are pinned to the static M defaults (25/2700) on
# every call below, so a writer that re-derives from env is caught.
require_cmd jq git
FXM="$TMP/g12-fxm"
FX_TICKET="CDT-667-TEST"
G12_META='{"iteration_cap":40,"wall_clock_cap_s":10800,"tier":"L","source":"mixed","signals":{"tasks":8,"projected_loc":600,"waves":3}}'
G12_AMBIENT="-u AUTOPILOT_BUDGET_META AUTOPILOT_ITERATION_CAP=25 AUTOPILOT_WALLCLOCK_CAP=2700"
G12_EPOCH=$(date +%s)
if ! git init -b master -q "$FXM"; then
  fail "g12c could not git-init the fixture MROOT $FXM"
else
  # g12c — seed the freeze card through the real writer, then re-run §3f
  # Path 1's freeze-select filter and require the snapshot verbatim.
  if ( cd "$FXM" && env $G12_AMBIENT AUTOPILOT_BUDGET_META="$G12_META" \
      bash "$APPEND_CARD_SH" \
      orchestrate "$FX_TICKET" plan-approve approve auto null 90 null \
      "orch-667-1" 1 100 orchestrator "CDT-667 freeze fixture" ) >/dev/null 2>&1; then
    pass "g12c freeze plan-approve card seeded on the fixture ledger"
  else
    fail "g12c append-card.sh rejected the freeze fixture"
  fi
  G12_CARDS=$( cd "$FXM" && bash "$READ_CARDS_SH" "$FX_TICKET" 2>/dev/null ) || G12_CARDS='[]'
  # Filter copied verbatim from skills/autopilot/self-answer.md §3f Path 1.
  G12_FREEZE=$(printf '%s' "$G12_CARDS" | jq -c --arg rid "orch-667-1" --arg res "false" '
    [.[] | select(.gate=="plan-approve" and .budget.tier!=null and .budget.source!=null and .budget.signals!=null and .actor!="advisor")
         | select(.run_id==$rid or $res=="true")]
    | last
    | if .==null then empty else .budget | {iteration_cap, wall_clock_cap_s, tier, source, signals} end
  ')
  if [ "$G12_FREEZE" = "$G12_META" ]; then
    pass "g12c §3f Path-1 freeze filter mirrors the freeze verbatim ($G12_META)"
  else
    fail "g12c freeze filter gave '$G12_FREEZE' expected '$G12_META'"
  fi

  # g12g — the actor guard bites: a LATER plan-approve card written by the
  # advisor actor (full nested keys, the M43 mirror shape, carrying the
  # run's own run_id) must NOT become the freeze source — the filter skips
  # it and the orchestrator card's snapshot survives as the freeze.
  if ( cd "$FXM" && env $G12_AMBIENT AUTOPILOT_BUDGET_META="$G12_META" \
      bash "$APPEND_CARD_SH" \
      orchestrate "$FX_TICKET" plan-approve approve auto null 90 null \
      "orch-667-1" 1 100 advisor "CDT-667 advisor mirror card (never a freeze source)" \
      --advisor-json /dev/null ) >/dev/null 2>&1; then
    G12_ADV=$( cd "$FXM" && bash "$READ_CARDS_SH" "$FX_TICKET" 2>/dev/null \
      | jq -c --arg rid "orch-667-1" --arg res "false" '
        [.[] | select(.gate=="plan-approve" and .budget.tier!=null and .budget.source!=null and .budget.signals!=null and .actor!="advisor")
             | select(.run_id==$rid or $res=="true")]
        | last
        | if .==null then empty else .budget | {iteration_cap, wall_clock_cap_s, tier, source, signals} end' )
    if [ "$G12_ADV" = "$G12_META" ]; then
      pass "g12g advisor plan-approve card is not a freeze source (the orchestrator freeze survives)"
    else
      fail "g12g the filter returned '$G12_ADV' — an advisor card became the freeze"
    fi
  else
    fail "g12g could not seed the advisor mirror card"
  fi

  # g12d — budget-check.sh argc=4 on the copied caps reports those caps, with
  # the ambient caps set to the static M defaults in the same environment.
  G12_BC=$( ( cd "$FXM" && env $G12_AMBIENT bash "$BUDGET_CHECK_SH" 1 "$G12_EPOCH" 40 10800 ) || true )
  if printf '%s' "$G12_BC" | jq -e \
      '.iteration_cap == 40 and .wall_clock_cap_s == 10800 and .blocking_condition == null' >/dev/null 2>&1; then
    pass "g12d budget-check.sh argc=4 uses the copied caps (40/10800), not the ambient 25/2700"
  else
    fail "g12d budget-check.sh argc=4 gave '$G12_BC' — caps not copied from the freeze"
  fi

  # g12e — the appended card #2 carries the freeze verbatim when META is set.
  if ( cd "$FXM" && env $G12_AMBIENT AUTOPILOT_BUDGET_META="$G12_META" \
      bash "$APPEND_CARD_SH" \
      orchestrate "$FX_TICKET" ship-choice merge auto null 90 null \
      "orch-667-1" 2 3600 ship-gate-council "CDT-667 card #2 (frozen caps)" \
      full "graded: full" ) >/dev/null 2>&1; then
    pass "g12e card #2 appended argc 15 on the fixture ledger"
  else
    fail "g12e append-card.sh rejected the card #2 fixture"
  fi
  G12_CARD2=$( cd "$FXM" && bash "$READ_CARDS_SH" "$FX_TICKET" 2>/dev/null \
    | jq -c 'map(select(.actor == "ship-gate-council")) | last' )
  if printf '%s' "$G12_CARD2" | jq -e \
      '.budget.wall_clock_cap_s == 10800 and .budget.iteration_cap == 40
       and .budget.tier == "L" and .budget.source == "mixed"
       and .budget.signals.tasks == 8' >/dev/null 2>&1; then
    pass "g12e card #2 records the freeze verbatim (wall_clock_cap_s 10800, tier L, mixed, signals.tasks 8)"
  else
    fail "g12e card #2 budget is '$(printf '%s' "$G12_CARD2" | jq -c '.budget')' — expected the 40/10800 L/mixed freeze"
  fi

  # g12f — the defect control: with no META the writer falls back to the ambient
  # caps, which is exactly the CDT-660 ledger signature (2700 recorded
  # post-freeze). This proves g12e bites on a real env-derived card.
  if ( cd "$FXM" && env $G12_AMBIENT \
      bash "$APPEND_CARD_SH" \
      orchestrate "$FX_TICKET" ship-choice merge auto null 90 null \
      "orch-667-2" 3 3600 ship-gate-council "CDT-667 ambient control card" \
      full "graded: full" ) >/dev/null 2>&1; then
    G12_CTL=$( cd "$FXM" && bash "$READ_CARDS_SH" "$FX_TICKET" 2>/dev/null \
      | jq -c 'map(select(.run_id == "orch-667-2")) | last' )
    if printf '%s' "$G12_CTL" | jq -e \
        '.budget.wall_clock_cap_s == 2700 and .budget.tier == null' >/dev/null 2>&1; then
      pass "g12f no-META card records the ambient 2700 default — the CDT-660 defect shape g12e must not"
    else
      fail "g12f control card budget is '$(printf '%s' "$G12_CTL" | jq -c '.budget')' — expected the ambient 2700"
    fi
  else
    fail "g12f append-card.sh rejected the no-META control card"
  fi

  rm -f "$FXM/.claude/autopilot/$FX_TICKET.jsonl"
fi

# =============================================================================
# g13 (CDT-818 rework, TL review) — the merge-base probe has ONE implementation:
# skills/autopilot/merge-base-range.sh, N3a's `origin/HEAD` probe extracted.
# §3a (the M14(e) tier grade) and §4c (the CDT-818 deferred-claim audit) are
# separate shells (SPEC-021 C1), so each fence RE-RESOLVES the range by CALLING
# this script — a shared implementation, not a second default-branch resolution
# path (SPEC-033 M14(e)).
#   g13a — resolves a range: `DEFAULT=` + `MERGE_BASE=` on stdout, exit 0
#   g13b — no `origin/HEAD`: non-zero exit, empty stdout, the cause on stderr
#   g13c — the §3a and §4c fences both call the script (one bite each)
#   g13e — the doc carries no executable copy of the probe (with a bite)
# =============================================================================
MERGE_RANGE_SH="$SCRIPT_DIR/merge-base-range.sh"
PROBE_LIT='DEFAULT_REF=$(git symbolic-ref refs/remotes/origin/HEAD)'
PROBE_SNIP="$PROBE_LIT"
g13_sec_call() {  # g13_sec_call <3a|4c> <file> -- print that §3x/§4x extract
  case "$1" in
    3a) extract_sgc_3a "$2" ;;
    4c) extract_sgc_4c "$2" ;;
  esac
}

if [ ! -f "$MERGE_RANGE_SH" ]; then
  fail "g13a skills/autopilot/merge-base-range.sh is missing"
elif [ ! -x "$MERGE_RANGE_SH" ]; then
  fail "g13a skills/autopilot/merge-base-range.sh is not executable (fences call it by path)"
else
  pass "g13a skills/autopilot/merge-base-range.sh is present and executable"
  require_cmd git
  # Fixture: a private repo with origin/master and origin/HEAD, exactly the
  # shape §3a/§4c run against.
  MRFX="$TMP/g13-repo"
  mkdir -p "$MRFX"
  git init -b master -q "$MRFX"
  git -C "$MRFX" config user.email fixture@example.invalid
  git -C "$MRFX" config user.name "fixture"
  printf '%s\n' 'package board' > "$MRFX/board.go"
  git -C "$MRFX" add board.go
  git -C "$MRFX" commit -q -m "base commit"
  git -C "$MRFX" update-ref refs/remotes/origin/master HEAD
  git -C "$MRFX" symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/master
  MR_BASE=$(git -C "$MRFX" merge-base origin/master HEAD)
  MR_ERR="$TMP/g13-a.err"
  MR_OUT=$( cd "$MRFX" && bash "$MERGE_RANGE_SH" 2>"$MR_ERR" ) && MR_RC=0 || MR_RC=$?
  MR_DEFAULT=$(printf '%s\n' "$MR_OUT" | sed -n 's/^DEFAULT=//p')
  MR_GOT=$(printf '%s\n' "$MR_OUT" | sed -n 's/^MERGE_BASE=//p')
  if [ "$MR_RC" -eq 0 ] && [ "$MR_DEFAULT" = "origin/master" ] && [ "$MR_GOT" = "$MR_BASE" ]; then
    pass "g13a resolved range: DEFAULT=origin/master, MERGE_BASE=$MR_GOT, exit 0"
  else
    fail "g13a probe gave rc=$MR_RC DEFAULT='$MR_DEFAULT' MERGE_BASE='$MR_GOT' (want origin/master / $MR_BASE; stderr: $(tr '\n' ' ' < "$MR_ERR"))"
  fi

  # g13b — a repo with no origin/HEAD at all: fail closed, print nothing.
  MRFX2="$TMP/g13-bare"
  mkdir -p "$MRFX2"
  git init -b master -q "$MRFX2"
  git -C "$MRFX2" config user.email fixture@example.invalid
  git -C "$MRFX2" config user.name "fixture"
  printf '%s\n' 'package board' > "$MRFX2/board.go"
  git -C "$MRFX2" add board.go
  git -C "$MRFX2" commit -q -m "base commit"
  MRB_ERR="$TMP/g13-b.err"
  MRB_OUT=$( cd "$MRFX2" && bash "$MERGE_RANGE_SH" 2>"$MRB_ERR" ) && MRB_RC=0 || MRB_RC=$?
  if [ "$MRB_RC" -ne 0 ] && [ -z "$MRB_OUT" ] && [ -s "$MRB_ERR" ]; then
    pass "g13b unresolvable origin/HEAD: exit $MRB_RC, empty stdout, a cause on stderr"
  else
    fail "g13b unresolvable origin/HEAD gave rc=$MRB_RC stdout='$MRB_OUT' stderr-bytes=$(wc -c < "$MRB_ERR" | tr -d ' ') (want non-zero, empty stdout, a stderr cause)"
  fi
fi

# g13c — both fences resolve through the script, not a copy of the probe.
for g13_sec in 3a 4c; do
  g13_sec_call "$g13_sec" "$SG" > "$TMP/g13-live-$g13_sec.md"
  if [ ! -s "$TMP/g13-live-$g13_sec.md" ]; then
    fail "g13c could not extract §$g13_sec from ship-gate-council.md"
  elif has "$TMP/g13-live-$g13_sec.md" "skills/autopilot/merge-base-range.sh"; then
    pass "g13c §$g13_sec resolves the range through skills/autopilot/merge-base-range.sh"
  else
    fail "g13c §$g13_sec does not call skills/autopilot/merge-base-range.sh"
  fi
  remove_all_substr "$SG" "$TMP/g13-$g13_sec-mut.md" "skills/autopilot/merge-base-range.sh"
  g13_sec_call "$g13_sec" "$TMP/g13-$g13_sec-mut.md" > "$TMP/g13-$g13_sec-mutsec.md"
  if has "$TMP/g13-$g13_sec-mutsec.md" "skills/autopilot/merge-base-range.sh"; then
    fail "g13c-bite §$g13_sec still names the probe script after the mutation"
  else
    pass "g13c-bite mutated §$g13_sec loses the probe call -> check would fail"
  fi
done

# g13e — the doc holds no executable copy of the probe: one implementation, in the script.
# (The §3a prose table may name the git command; the code lives only in the script.)
if has "$SG" "$PROBE_LIT"; then
  fail "g13e ship-gate-council.md still carries its own executable copy of the probe"
else
  pass "g13e ship-gate-council.md carries no executable copy of the probe"
fi
env SGC_PROBE="$PROBE_SNIP" awk '
  BEGIN { p = ENVIRON["SGC_PROBE"] }
  { print }
  /^### 3a\./ && !d { print p; d = 1 }
' "$SG" > "$TMP/g13-e-mut.md"
if has "$TMP/g13-e-mut.md" "$PROBE_LIT"; then
  pass "g13e-bite injected probe copy in §3a is detected -> check would fail"
else
  fail "g13e-bite injected probe copy in §3a was not detected"
fi

# =============================================================================
# a6 (WP 1-16 AC F) — SPEC-033 and SPEC-013 each carry a dated 2026-09-28
# WP 1-16 row naming the recipe, the budget, the no-elision rule and the
# judge caps.
# =============================================================================
ROW3=$(grep '| 2026-09-28 |' "$SPEC" | grep 'WP 1-16' || true)
if [ -n "$ROW3" ] \
  && grep -q 'M14(g)' <<<"$ROW3" \
  && grep -q 'M14(j)' <<<"$ROW3" \
  && grep -q 'elision' <<<"$ROW3" \
  && grep -q '79' <<<"$ROW3" \
  && grep -q 'can only lower a confidence' <<<"$ROW3"
then
  pass "a6 SPEC-033: dated WP 1-16 row names M14(g), M14(j), elision, 79 and 'can only lower a confidence'"
else
  fail "a6 SPEC-033: WP 1-16 row missing or missing one of its required citations"
fi
remove_all_substr "$SPEC" "$TMP/a6-spec-mut.md" "can only lower a confidence"
MUT_ROW3=$(grep '| 2026-09-28 |' "$TMP/a6-spec-mut.md" | grep 'WP 1-16' || true)
if grep -q 'can only lower a confidence' <<<"$MUT_ROW3"; then
  fail "a6-bite mutation did not remove the 'can only lower a confidence' phrase"
else
  pass "a6-bite mutated row loses 'can only lower a confidence' -> check would fail"
fi

ROW4=$(grep '| 2026-09-28 |' "$SPEC013" | grep 'WP 1-16' || true)
if [ -n "$ROW4" ]; then
  pass "a6 SPEC-013: has a dated 2026-09-28 WP 1-16 row"
else
  fail "a6 SPEC-013: missing a dated 2026-09-28 WP 1-16 row"
fi
remove_all_substr "$SPEC013" "$TMP/a6-spec013-mut.md" "WP 1-16"
MUT_ROW4=$(grep '| 2026-09-28 |' "$TMP/a6-spec013-mut.md" | grep 'WP 1-16' || true)
if [ -n "$MUT_ROW4" ]; then
  fail "a6-bite SPEC-013 mutation did not remove the WP 1-16 row"
else
  pass "a6-bite SPEC-013 mutated row loses 'WP 1-16' -> check would fail"
fi


# =============================================================================
# a7 (WP 1-16 AC F) — ship-gate-council.md §3b (only) names "finder recipe"
# and does not restate the recipe's own step headings. Scoped to the §3b
# extract, not the whole file: `M14(g)` alone would pass at base (TL review
# L4 — the citation this AC pins is the new "finder recipe" sentence, which
# did not exist before this WP; `M14(g)` by itself is not new to §3b).
# =============================================================================
extract_sgc_3b "$SG" > "$TMP/a7-live-3b.md"
if [ ! -s "$TMP/a7-live-3b.md" ]; then
  fail "a7 could not extract §3b block from ship-gate-council.md"
elif has "$TMP/a7-live-3b.md" "finder recipe" && ! has "$TMP/a7-live-3b.md" "RECIPE STEP"; then
  pass "a7 ship-gate-council.md §3b: names 'finder recipe', no RECIPE STEP restatement"
else
  fail "a7 ship-gate-council.md §3b: missing 'finder recipe' citation, or restates RECIPE STEP"
fi

# Bite: remove the 'finder recipe' phrase and confirm the §3b extract loses it.
remove_line_substr "$SG" "$TMP/a7-sg-mut.md" "finder recipe"
extract_sgc_3b "$TMP/a7-sg-mut.md" > "$TMP/a7-mut-3b.md"
if has "$TMP/a7-mut-3b.md" "finder recipe"; then
  fail "a7-bite mutation did not remove the 'finder recipe' citation"
else
  pass "a7-bite mutated §3b loses 'finder recipe' -> check would fail"
fi

# Bite: inject a 'RECIPE STEP' restatement INSIDE §3b (not merely appended
# at end of file, which the old whole-file check would have wrongly missed
# once scoped) and confirm the §3b extract catches it.
# Portable insert: GNU sed's one-line `a TEXT` is rejected by BSD sed, so the
# injection goes through awk instead (first §3b heading only — the file has one).
awk '{print} /^### 3b\./ && !d { print "RECIPE STEP 1"; d=1 }' "$SG" > "$TMP/a7-sg-mut2.md"
extract_sgc_3b "$TMP/a7-sg-mut2.md" > "$TMP/a7-mut2-3b.md"
if has "$TMP/a7-mut2-3b.md" "RECIPE STEP"; then
  pass "a7-bite injected 'RECIPE STEP' restatement inside §3b is detected -> check would fail"
else
  fail "a7-bite injected 'RECIPE STEP' restatement inside §3b was not detected"
fi

# =============================================================================
echo "----------------------------------------"
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ]
