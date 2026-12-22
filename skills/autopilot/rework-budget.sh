#!/usr/bin/env bash
#
# autopilot/rework-budget.sh — SPEC-033 M17 (### CDT-896) light-tier
# extra-review-round evaluator (deterministic; no LLM, no network).
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# The grant/halt rule itself is single-homed in SPEC-033 M17 (a)–(d)
# (operational mirror: skills/autopilot/SKILL.md § "Light-tier automatic
# extra review round"); this header pins only this CLI's I/O contract.
#
# Usage:
#   rework-budget.sh            # round data as JSON on stdin
#   rework-budget.sh <path>     # ...or read it from a file path
#
# Input: EXACTLY ONE JSON object (multi-document streams and arrays are
# malformed → halt):
#   { "autopilot_on": bool, "tier": string, "extra_round_granted": bool,
#     "round1": {"blocking": [{"file","test","identity"}], "notes": [...]?},
#     "round2": {"blocking": [...], "notes": [...]?} }
#   - one blocker = one BLOCKING finding: file path, test file/command, and a
#     defect identity (AC id, symbol, or line). Values are trim-normalized
#     before validation and before the M17 (c) repeat comparison.
#     Non-blocking notes are excluded from every check. Unknown keys (size,
#     counted_loc, projected_loc, ...) are IGNORED — counted size alone
#     never grants (### CDT-896 AC E).
#   - concreteness proxy (deterministic): a FILE is concrete iff it is a
#     non-blank token without whitespace (a quoted path containing a space
#     is not concrete — accepted limitation). A TEST is concrete iff it is
#     a path-shaped single token (contains '/' or '.'), a lone runner token
#     (e.g. `pytest`), or a runner token followed by argument tokens that
#     are each a flag, an integer, a path-shaped token, or a test-vocabulary
#     word (test, run, exec, spec, lint, ...). Prose is not concrete — not
#     even with trailing punctuation ("see above.") or when it merely starts
#     with a runner word ("go ahead and fix it", "make sure it works").
#
# Verdict: grant (exit 0) iff SPEC-033 M17 (a)–(d) all hold on the normalized
# data; halt (exit 1) otherwise — the existing BC1 plan-approve halt stands
# (SPEC-033 M8). Malformed input (unparseable, not exactly one JSON document,
# empty, shape-invalid) fails CLOSED to halt (### CDT-896 AC A). Only a
# usage/environment error (argc > 1, unreadable path, jq absent) exits 64.
#
# stdout (grant and halt alike): ONE compact JSON line:
#   {"verdict":"grant"|"halt","reason":"<one line>"}
#
# Side-effect free: the card write belongs to the caller (append-card.sh),
# per SPEC-033 M17.

set -euo pipefail
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

USAGE='Usage: rework-budget.sh [<findings-json-path>]  (reads stdin when no path is given)'

die() {
  echo "error: $1" >&2
  echo "$USAGE" >&2
  exit 64
}

emit_halt() {
  # Halt verdict on stdout, exit 1. --arg keeps arbitrary text out of code.
  jq -cn --arg r "$1" '{verdict: "halt", reason: $r}'
  exit 1
}

[ $# -le 1 ] || die "expected at most one argument (path to findings JSON), got $#"
command -v jq >/dev/null 2>&1 || die "jq not found; cannot evaluate the light-tier rework budget"

if [ $# -eq 1 ]; then
  [ -f "$1" ] && [ -r "$1" ] || die "findings JSON not readable: $1"
  INPUT=$(cat "$1")
else
  INPUT=$(cat)
fi

[ -n "$INPUT" ] || emit_halt "malformed round data: empty input"

# Fail closed on non-single-document input BEFORE evaluating: jq evaluates
# every document of a stream independently, so two concatenated objects would
# otherwise emit two verdict lines. Unparseable input fails here too.
DOCS=$(printf '%s' "$INPUT" | jq -sc 'length' 2>/dev/null) \
  || emit_halt "malformed round data: input is not parseable JSON"
[ "$DOCS" = "1" ] \
  || emit_halt "malformed round data: input is not exactly one JSON document (got $DOCS)"

PROG=$(cat <<'JQEOF'
def trim: gsub("^[ \t\r\n]+"; "") | gsub("[ \t\r\n]+$"; "");
def nnstr: type == "string" and ((trim) | length > 0);
def toks: (trim) | gsub("[ \t\r\n]+"; " ") | split(" ");
def runners: ["make","npm","npx","pnpm","yarn","bun","deno","node","go","cargo",
  "pytest","tox","python","python3","bash","sh","zsh","rspec","rake","bundle",
  "ruby","prove","jest","vitest","mocha","mvn","gradle","dotnet","mix","ctest",
  "cmake","perl","php","phpunit","uv","poetry","turbo","bazel"];
def pathform: test("/|[.]");
def argwords: ["run","exec","test","tests","spec","specs","check","checks","lint",
  "vet","fmt","unit","integration","e2e","smoke","cov","coverage","pytest",
  "rspec","jest","vitest","mocha","phpunit","tox"];
def argish: . as $t
  | (test("^--?[A-Za-z0-9]")) or ($t | pathform)
  or (test("^[0-9]+$")) or (argwords | index($t));
def fileish: nnstr and ((trim) | test("[ \t]") | not);
def testish: . as $s
  | (($s | type) == "string")
  and (($s | trim) | length > 0)
  and (($s | toks) as $tk
       | if ($tk | length) == 1
         then ($tk[0] | (pathform or (runners | index($tk[0]))))
         else (runners | index($tk[0])) and (all($tk[1:][]; argish))
         end);
def bshape: type == "object"
  and (.file | type == "string") and (.test | type == "string")
  and (.identity | type == "string");
def rshape: type == "object" and has("blocking")
  and (.blocking | type == "array") and (all(.blocking[]; bshape));
def norm: map(.file |= trim | .test |= trim | .identity |= trim);
def halt($r): {verdict: "halt", reason: $r};
if type != "object" then halt("malformed round data: input is not a JSON object")
elif (has("autopilot_on") | not) or (.autopilot_on | type) != "boolean"
  then halt("malformed round data: autopilot_on missing or not a boolean")
elif (has("tier") | not) or (.tier | type) != "string"
  then halt("malformed round data: tier missing or not a string")
elif (has("extra_round_granted") | not) or (.extra_round_granted | type) != "boolean"
  then halt("malformed round data: extra_round_granted missing or not a boolean")
elif (has("round1") | not) or (.round1 | rshape | not)
  then halt("malformed round data: round1.blocking shape invalid")
elif (has("round2") | not) or (.round2 | rshape | not)
  then halt("malformed round data: round2.blocking shape invalid")
elif .autopilot_on | not
  then halt("autopilot off — the rule is autopilot-only")
elif .tier != "light"
  then halt("tier '\(.tier)' is not light — the rule is light-tier-only")
elif .extra_round_granted
  then halt("an automatic extra round was already granted for this task (no second extra round)")
else
  (.round1.blocking | norm) as $r1 | (.round2.blocking | norm) as $r2
  | ($r1 | length) as $n1 | ($r2 | length) as $n2
  | if $n2 >= $n1 then
      halt("round-2 blocking count \($n2) is not below round-1 count \($n1)")
    elif (all($r2[]; (.file | fileish) and (.test | testish)) | not) then
      (reduce range(0; $n2) as $i (null;
         if . != null then .
         elif (($r2[$i].file | fileish) and ($r2[$i].test | testish)) then .
         else $i + 1 end)) as $bad
      | halt("round-2 blocking finding \($bad) names no concrete file path and test")
    else
      (reduce range(0; $n2) as $i (null;
         if . != null then .
         elif any($r1[]; .file == $r2[$i].file and .identity == $r2[$i].identity) then $i + 1
         else . end)) as $rep
      | if $rep != null then
          halt("round-2 blocking finding \($rep) repeats a round-1 finding (file \($r2[$rep - 1].file), identity \($r2[$rep - 1].identity))")
        else
          {verdict: "grant",
           reason: "round-2 blocking \($n2) < round-1 blocking \($n1); each blocker names a file and a test; no repeat; no prior extra round"}
        end
    end
end
JQEOF
)

# Defense in depth: a single document that still yields no/extra verdict line
# fails CLOSED to the halt verdict, never a crash, never a grant.
OUT=$(printf '%s' "$INPUT" | jq -c "$PROG" 2>/dev/null) \
  || emit_halt "malformed round data: input is not parseable JSON"
[ "$(printf '%s\n' "$OUT" | grep -c .)" = "1" ] \
  || emit_halt "malformed round data: input produced no single verdict"
printf '%s\n' "$OUT"

VERDICT=$(printf '%s' "$OUT" | jq -r '.verdict')
if [ "$VERDICT" = "grant" ]; then
  exit 0
fi
exit 1
