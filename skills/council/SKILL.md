---
name: council
description: |
  Adversarial council tribunal — reality-checks claims with material evidence.
  Spawns blind investigators, prosecutor, devil's advocate, and a tool-less
  judge. Issues per-claim verdicts with confidence scores. Use mid-session
  to audit a shaky claim, after a debug session to verify "all green", or
  on a plan file to find unverified assumptions. Shares an engine with
  /review-and-commit (diff-mode preset). This file is also the engine
  protocol — the contract every component in skills/council/ codes against;
  authoritative source of truth for all MUSTs:
  specs/core/SPEC-013-adversarial-council-tribunal.md.
argument-hint: '"<claim>" | --session [--last N] | --diff | --plan <path> | --from-retro <id> | --blind [--teams N] [--lenses L1,L2] [--target <path>] [--task-id <id>] [--workflow] [--external[=codex|gemini]] [--council-tier=<light|full>] [--concurrency N] [--why]'
---

# council — Adversarial Council Tribunal

One Surface, two contracts in one file. As the user-facing Surface it parses
the invocation, invokes `skills/council/engine.sh` for deterministic
scaffolding, then drives the LLM tribunal phases (claim extraction, parallel
investigation, prosecution, defense, judgment) via Task tool subagent
spawns — or, on opt-in, via the Workflow driver `skills/council/workflow.js`.
The `--blind` scope is a **distinct execution path** (no tribunal Phases 1–5):
multi-team peer review with semantic clustering; protocol in
`skills/council/phases-blind.md` § Blind-review path. The Phase 1–7 driver
text lives in the stage files the § Load protocol router names: Phases 1–2 +
the wave-plan emitter in `phases-0-2.md`, Phases 3–5 in `phases-4-5.md`,
Phase 2.5 + the `--blind` path in `phases-blind.md`, finalize/summary, the
error table and the rules in `phases-6-7.md`; the shared tier-grading
procedure §§ 1.5.2–1.5.5 and the SPEC-013 traceability table live in
`reference.md`. As the engine protocol it carries the Invariants and the
router that every component in `skills/council/` codes against — `engine.sh`,
the prompt templates, the report templates, the diff-mode preset and
`skills/review-and-commit/SKILL.md`.

Host note: on hosts without Claude-only tools (`SendMessage`,
`AskUserQuestion`), degrade per `docs/host-tool-map.md` — print the
would-be action, or halt per the gate's fail mode.

## Arguments

The user's arguments arrive as the text that trails the `/dev-team:council`
invocation, verbatim.

- `/council "<claim text>"` — audit a single pasted claim
- `/council --session [--last N]` — audit a slice of the current session transcript
- `/council --diff` — audit the staged diff at the tier Step 1.5 grades. `/review-and-commit` is this path with `--tier full`, optional SAST and impact pre-steps, and a commit gate. The two commands are not the same. Both render the user-facing review from `skills/council/templates/legacy-review.md`.
- `/council --plan <path>` — audit a plan file for unverified assumptions (Phase 1 uses `plan-extractor.md`)
- `/council --from-retro <anchor-id>` — audit a /retro fabrication anchor (reads `$MROOT/.claude/retro/anchors/<id>.json`)
- `/council --blind` — multi-team blind peer review
- `/council --blind --teams N` — N unconstrained reviewers (default: 3)
- `/council --blind --lenses L1,L2,...` — lens reviewers (default: `security,contributor,spec`)
- `/council --blind --target <path>` — narrow file scope (default: full project)
- `/council --task-id <id>` — explicit task binding for verdict-to-task index entry
- `/council --workflow` — opt-in Workflow execution path (CDV-196); also `COUNCIL_WORKFLOW=1` — **not** applied to `--blind`
- `/council --why` — print short debug section after summary (flavors, Phase 3 specialist reason, claim budget, preset source)
- `/council --external` — optional external investigator slot (codex → gemini; first available). Graceful skip if none installed. Forms: `--external`, `--external=codex`, `--external=gemini`
- `/council --council-tier=<light|full>` — externally-supplied tier override (SPEC-013 § Council tiering). Honored at **any** scope; this Surface never auto-grades on its own (§ 1.5.1) — this flag passes straight through to `engine.sh preflight --tier`. Callers: the autopilot ship gate (`skills/autopilot/ship-gate-council.md`, M14(e)) and the orchestrated task gate (`skills/orchestrate/SKILL.md`, `requires_council: true` tasks). `skip` is **not** a legal value here — a caller wanting `skip` MUST short-circuit before ever invoking `/council` (SPEC-013 § Council tiering; `engine.sh` independently refuses `--tier skip`) — see Hard fails below.
- `/council --concurrency N` — Spawn concurrency cap (SPEC-013 § Spawn concurrency cap, CDT-573): at most `N` fleet subagent spawns in flight for this run, `N` an integer ≥ 1, no upper ceiling. Orthogonal to every scope flag and to `--workflow` / `--council-tier`. Resolution is `--concurrency N` > `COUNCIL_CONCURRENCY` > Model map `concurrency`, through `skills/model-map/resolve-concurrency.sh` (this Surface never re-implements that order). Unset at every layer = unbounded: today's single-wave fan-out, unchanged. Overflow queues into later batches; nothing is dropped and queueing is **not** the CDV-199 degradation path. Forms: `--concurrency 2` and `--concurrency=2`. A non-integer, a value < 1, or a missing argument fails closed at Step 0.5 with exit 64 + usage, before any spawn.
- `/council` — no scope, fails loudly with usage

Scope flags are mutually exclusive. Exactly one of `"<claim>"`, `--session`,
`--diff`, `--plan`, `--from-retro`, or `--blind` must be supplied.
`--teams` / `--lenses` / `--target` are **blind-path parity flags only** —
supplying any without `--blind` is a hard fail. `--workflow`, `--external`,
`--concurrency`, and `--why` are orthogonal to tribunal scopes; `--workflow`
MUST NOT apply to `--blind`. There is **no** `--no-council` flag (Tier-1
reverse-validation self-call removed).

Available lenses: `security`, `contributor`, `spec`, `architecture`, `logic`.


## Step 0: Resolve roots

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
```


## Step 0.5: Scope parse + `--blind` early route

From the user invocation, detect scope flags and parity flags:

| Flag | Effect |
|---|---|
| `"<claim text>"` | scope=`claim` |
| `--session` | scope=`session` |
| `--diff` | scope=`diff` |
| `--plan <path>` | scope=`plan` |
| `--from-retro <id>` | scope=`from-retro` |
| `--blind` | scope=`blind` → **jump to the Blind-review path in `skills/council/phases-blind.md`** (skip Steps 1–6 tribunal) |
| `--teams N` | blind parity only (default 3) |
| `--lenses L1,L2,...` | blind parity only (default `security,contributor,spec`) |
| `--target <path>` | blind parity only (default full project) |
| `--council-tier=<light\|full>` | orthogonal flag, not a scope selector — captured here as `$COUNCIL_TIER_FLAG` so a malformed value fails at the earliest point, same as the scope/blind checks below; consumed at § 1.5 |
| `--workflow` | orthogonal, not a scope. Set `_COUNCIL_WORKFLOW_FLAG=1` here. Step 2.5 reads it. `COUNCIL_WORKFLOW=1` is the env equivalent. Do not invent a second workflow switch |
| `--concurrency N` | orthogonal, not a scope — the Spawn concurrency cap (CDT-573). Captured and validated in the Step 0.5 fence below (exit 64 + usage on a bad value, before any spawn, on the `--blind` path too). Step 2 re-reads the same words and passes `--concurrency` to preflight, which owns resolution through `resolve-concurrency.sh` |

Hard fails (print usage, exit non-zero) — do **not** continue:

1. Zero scope flags, or more than one of `"<claim>"|--session|--diff|--plan|--from-retro|--blind`
2. Any of `--teams` / `--lenses` / `--target` without `--blind`
3. Unknown lens name (not in: security, contributor, spec, architecture, logic)
4. `--target` path missing when supplied
5. `--teams` not a positive integer
6. `--council-tier` present with a value not in `{light, full}` — this includes `skip`:
   `skip` is a legal `council_tier` vocabulary member (SPEC-013 § Council tiering) but is
   **never a legal value on a `/council` invocation** — a caller wanting `skip` MUST
   short-circuit before ever invoking `/council` at all (its own orchestrating procedure
   records the audit trail directly; this Surface never runs). `engine.sh`
   independently refuses `--tier skip` if this were ever bypassed — this hard fail is the
   earlier, loud rejection point.
7. `--concurrency` present with a value that is not an integer ≥ 1, or with no
   value at all (including `--concurrency=` with nothing after the `=`): print the
   usage string below and **exit 64** (SPEC-013 § Spawn concurrency cap, CDT-573).
   Validation runs through `skills/model-map/resolve-concurrency.sh --flag N` — the
   one merge helper — so this Surface never re-implements the cap grammar. This is
   the only `/council` flag whose invalid value is `64`; the scope, parity, and tier
   hard fails above keep their exits, and `engine.sh preflight` independently
   re-validates and also exits `64` with no plan written. Exit `64` means EX_DATAERR:
   zero side effects — no plan file, no engine state-dir write, no spawn.

Usage string on fail:

```
Usage: /council "<claim>" | --session [--last N] | --diff | --plan <path> | --from-retro <id> | --blind [--teams N] [--lenses L1,L2,...] [--target <path>]
       [--task-id <id>] [--workflow] [--external[=codex|gemini]] [--council-tier=<light|full>] [--concurrency N] [--why]

Scope flags are mutually exclusive. --teams/--lenses/--target require --blind.
--council-tier accepts only light or full (never skip — short-circuit before invoking /council).
--concurrency takes an integer >= 1 (no upper ceiling); omit it for an unbounded fan-out.
Available lenses: security, contributor, spec, architecture, logic
```

When scope is `blind`, follow the Blind-review path in `skills/council/phases-blind.md` and **stop**
(do not invoke `engine.sh` preflight or tribunal phases). All other scopes
continue at Step 1.

This fence is its own shell. Set the workflow flag here. Step 2.5 parses the
same words again. Do not read this variable from a later fence.

```bash
# The user's arguments arrive as the text trailing this skill's invocation.
# Copy them verbatim into the quoted heredoc body (skill-lint C9): a Bash-tool
# fence is a fresh shell with no positional arguments.
read_args() {
  cat <<'__A__'
<user-arguments>
__A__
}
ARGS=$(read_args)
set -f; set -- $ARGS; set +f
_COUNCIL_WORKFLOW_FLAG=0
for _a in "$@"; do
  if [ "$_a" = "--workflow" ]; then
    _COUNCIL_WORKFLOW_FLAG=1
  fi
done
if [ "${COUNCIL_WORKFLOW:-}" = "1" ]; then
  _COUNCIL_WORKFLOW_FLAG=1
fi
```

### 0.5.1 — Validate `--concurrency` before anything runs (CDT-573)

This fence is its own shell: it re-reads the user's words. It runs on **every**
scope, including `--blind`, because the `--blind` route jumps to its own path
before Step 2 — so a malformed cap must die here, not in a phase fence. The
grammar is NOT re-implemented here: the value is validated by
`skills/model-map/resolve-concurrency.sh --flag N`, the one merge helper
(SPEC-037 M31–M33). Exit `64` + usage, zero side effects: no plan file, no
engine state-dir write, no spawn.

```bash
# The user's arguments arrive as the text trailing this skill's invocation.
# Copy them verbatim into the quoted heredoc body (skill-lint C9): a Bash-tool
# fence is a fresh shell with no positional arguments.
read_args() {
  cat <<'__A__'
<user-arguments>
__A__
}
ARGS=$(read_args)
set -f; set -- $ARGS; set +f
CONCURRENCY=""
_conc_given=0
while [ $# -gt 0 ]; do
  case "$1" in
    --concurrency)
      _conc_given=1
      if [ "$#" -lt 2 ]; then break; fi   # bare flag: empty value fails below
      CONCURRENCY="$2"; shift 2 ;;
    --concurrency=*)
      _conc_given=1; CONCURRENCY="${1#--concurrency=}"; shift ;;
    *) shift ;;
  esac
done
if [ "$_conc_given" = "1" ]; then
  PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
  RESOLVE_CONC=$(bash "$PDH/skills/plugin-dir.sh" file skills/model-map/resolve-concurrency.sh)
  if ! bash "$RESOLVE_CONC" --flag "$CONCURRENCY" >/dev/null 2>&1; then
    { echo "council error: --concurrency takes an integer >= 1 (got: '${CONCURRENCY:-<missing>}')";
      echo 'Usage: /council "<claim>" | --session [--last N] | --diff | --plan <path> | --from-retro <id> | --blind [--teams N] [--lenses L1,L2,...] [--target <path>]';
      echo '       [--task-id <id>] [--workflow] [--external[=codex|gemini]] [--council-tier=<light|full>] [--concurrency N] [--why]';
      echo 'Scope flags are mutually exclusive. --teams/--lenses/--target require --blind.';
      echo '--concurrency takes an integer >= 1 (no upper ceiling); omit it for an unbounded fan-out.'; } >&2
    exit 64
  fi
fi
```

An absent flag leaves `$CONCURRENCY` empty — that is **unbounded**, and this
command adds no cap text anywhere. Step 2 passes the value on; the engine
resolves env and Model map, and `plan.concurrency` is the single carrier of the
resolved number for the spawn fences and the report frontmatter.


## Step 1: Locate the engine

```bash
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
ENGINE_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/engine.sh)

if [ ! -x "$ENGINE_SH" ]; then
  echo "error: skills/council/engine.sh not found in the installed plugin cache" >&2
  exit 1
fi
```


## Step 1.5: Council tiering

An externally-supplied `--council-tier=<light|full>` (the DRI override) —
Step 0.5 already parsed and validated it into `$COUNCIL_TIER_FLAG`,
hard-failing loudly on any value outside `{light, full}` before this step
ever runs, so nothing further to validate here — is honored at **any**
scope and passes straight through to `--tier` (Step 2) with no grading run
at all. This is how BOTH the autopilot ship gate's claim-scope M14(e)
grading (`ship-gate-council.md` §3a/§3b, Task 5) and the task-gate's own
`--council-tier` flag (`skills/orchestrate/SKILL.md`, Task 6) reach
`engine.sh`. `skip` is not a legal value of `$COUNCIL_TIER_FLAG` — Step 0.5
rejects it before Step 1, and a caller wanting `skip` never invokes
`/council` in the first place (its own procedure records the audit trail
directly; see the Arguments section above).

### 1.5.1 — This Surface does not auto-grade

Every scope this Surface resolves on its own — including `--diff` — runs
`full` unconditionally unless `$COUNCIL_TIER_FLAG` says otherwise (the
passthrough above). Tiering applies only at the two gated call sites, never
automatically to a hand-typed `/council` invocation (SPEC-013 § Council
tiering: "Manual `/council` invocations outside those two sites are
unaffected and run `full`"). `--diff` **used to** auto-grade here; that
auto-trigger is removed because the orchestrated task gate binds **claim**
scope by product policy, not `--diff` (`skills/orchestrate/SKILL.md` §
council gate: claim audit prefers `verdict[]` / `generic`; `--diff` is not
the task-gate default). The SPEC-002 TaskCompleted hook is dual-shape — a
task-bound `finding[]` row with non-null `max_finding_confidence` at or
above threshold **can** pass the gate — so the ban on `--diff` at the task
gate is policy (claim audit), not structural impossibility. Removing the
auto-trigger left a hand-typed `/council --diff` with no `--council-tier`
flag as the auto-trigger's only remaining caller, outside this ticket's
declared scope. A hand-typed `/council --diff --council-tier=light` is
unaffected by this — that is the explicit DRI passthrough above, not
automatic grading.

§§ 1.5.2–1.5.4 are **not** something this Surface runs for its own `--diff`
scope any more — they define the shared `tier-grade.sh` + triage-call grading
*procedure* itself, kept at these exact section numbers in
`skills/council/reference.md` because `ship-gate-council.md` §3a/§3b (M14,
Task 5) cites them rather than duplicating them: that file resolves its
**own** diff (a merge-base range) and calls the same grader + triage call
independently, then supplies the *result* back here as `$COUNCIL_TIER_FLAG` —
the passthrough paragraph above is how that result actually reaches
`engine.sh`. Read `skills/council/reference.md` §§ 1.5.2–1.5.5 before running
the grading procedure.


## Step 2: Preflight

Translate the user CLI surface into the engine's `preflight` flags, then invoke
it. The engine does NOT accept the user-facing scope flags (`--session`,
`--diff`, etc.) directly — it takes a single `--scope <name>` plus a
`--scope-arg <value>` for whatever payload that scope carries. Translation:

| User invocation | Engine `preflight` args |
|---|---|
| `"<claim text>"` | `--scope claim --scope-arg "<claim text>"` |
| `--session` | `--scope session` |
| `--session --last N` | `--scope session --last N` |
| `--diff` | `--scope diff` |
| `--plan <path>` | `--scope plan --scope-arg <path>` (path must be readable; else exit 2) |
| `--from-retro <id>` | `--scope from-retro --scope-arg <id>` (loads `$MROOT/.claude/retro/anchors/<id>.json`; missing → exit 2) |
| `--task-id <id>` | `--task-id <id>` (passthrough) |
| `--why` | `--why` (passthrough) |
| `--external` / `--external=codex\|gemini` | `--external` / `--external=<tool>` (passthrough; CDV-207) |
| `$COUNCIL_TIER_FLAG` set (Step 0.5) | `--tier "$COUNCIL_TIER"` |
| `--concurrency N` / `--concurrency=N` (Step 0.5 § 0.5.1) | `--concurrency N` (passthrough only — this Surface never resolves env or Model map; the engine's helper owns the merge) |

The engine validates scope, resolves task-id (via `--task-id` flag →
`CLAUDE_TASK_ID` env → unbound), resolves preset (`--scope diff` → `diff-mode`,
`--scope plan|from-retro|claim|session` → `generic`), fails loudly on missing
scopes, bad plan paths, or missing retro anchors (exit 2). `--external` never
hard-fails solely for a missing CLI — plan.external.status is `skipped` and
internal investigators still run.

At any scope, `$COUNCIL_TIER_FLAG` (Step 0.5's already-validated
`--council-tier` value) passes through as a `--tier` preflight arg.
`$COUNCIL_TIER_FLAG` is always exactly `light` or `full` — Step 0.5 already
rejected any other value before this Surface got this far — so it carries no
injection risk and needs no sanitization. `--grading-reason` is deliberately
**not** passed — see `skills/council/reference.md` § 1.5.5 for why (no live supplier ever populates it over
this CLI; `engine.sh` synthesizes its own safe default when the flag is
omitted):

```bash
# This fence is a new shell. Read --council-tier from the user's words.
# Empty means no flag. Step 2.5 parses the same words again.
# The user's arguments arrive as the text trailing this skill's invocation.
# Copy them verbatim into the quoted heredoc body (skill-lint C9): a Bash-tool
# fence is a fresh shell with no positional arguments.
read_args() {
  cat <<'__A__'
<user-arguments>
__A__
}
ARGS=$(read_args)
set -f; set -- $ARGS; set +f
COUNCIL_TIER=""
for _a in "$@"; do
  case "$_a" in
    --council-tier=light) COUNCIL_TIER=light ;;
    --council-tier=full) COUNCIL_TIER=full ;;
    --council-tier=*)
      echo "council error: --council-tier accepts only light or full" >&2
      exit 2
      ;;
  esac
done
# Spawn concurrency cap (CDT-573). Re-read the same words; § 0.5.1 already
# rejected a malformed value, and the engine re-validates through the same
# merge helper. Empty means no flag — pass NOTHING, so the plan omits
# `concurrency` and the fan-out stays exactly as today.
CONCURRENCY=""
_conc_given=0
while [ $# -gt 0 ]; do
  case "$1" in
    --concurrency)
      _conc_given=1
      if [ "$#" -lt 2 ]; then break; fi
      CONCURRENCY="$2"; shift 2 ;;
    --concurrency=*)
      _conc_given=1; CONCURRENCY="${1#--concurrency=}"; shift ;;
    *) shift ;;
  esac
done
if [ "$_conc_given" = "1" ] && [ -z "$CONCURRENCY" ]; then
  echo "council error: --concurrency takes an integer >= 1 (got: <missing>)" >&2
  exit 64
fi
```

The engine rejects `--tier skip` (exit 2): `skip` short-circuits at the call
site (Step 0.5 / the caller's own procedure) and must never reach preflight.
Omitting `--tier` entirely runs `full`, as manual `/council` invocations do.

```bash template
# Template, not a spawn. Fill <translated-args> before you run it.
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
ENGINE_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/engine.sh)
PLAN_FILE=$(mktemp "${TMPDIR:-/tmp}/council-plan.XXXXXX.json") \
  || { echo "council error: mktemp failed for PLAN_FILE"; exit 1; }
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
mkdir -p "$MROOT/.claude/council"
printf '%s\n' "$PLAN_FILE" > "$MROOT/.claude/council/plan-path"

"$ENGINE_SH" preflight <translated-args> > "$PLAN_FILE"
EXIT=$?
```

When Step 0.5 § 0.5.1 saw `--concurrency`, `<translated-args>` carries
`--concurrency "$CONCURRENCY"`. When it did not, carry nothing: do not pass an
empty value, and do not pass a resolved number this Surface computed — the
engine resolves `COUNCIL_CONCURRENCY` and the Model map.

Exit code handling:

- **Exit 2 (no scope / bad plan path / missing retro anchor / mutually exclusive scopes):** print
  engine's stderr verbatim and exit. Do NOT continue. Missing or unreadable
  `--plan` path and missing `--from-retro` anchor file are exit 2.
- **Exit 4 (unknown preset):** print engine's stderr verbatim and exit.
- **Exit 8 (M14 per-AC split failure):** print engine's stderr verbatim
  (`m14-ac-split: <cause>`) and exit. Do NOT continue, do NOT write a report.
- **Exit 9 (report path exhausted, SPEC-013 Phase 6):** print engine's stderr
  verbatim and exit. Do NOT continue, do NOT write a report.
- **Exit 64 (invalid Spawn concurrency cap, SPEC-013 CDT-573):** print the
  usage string from § 0.5.1 and engine's stderr verbatim, then exit 64. The
  engine wrote no plan and touched no state dir. This is a preflight failure,
  never a silent fallback to unbounded — do NOT re-run without the cap.
- **Exit 0:** `$PLAN_FILE` contains the investigation-plan JSON. Proceed to
  Step 3.

The investigation-plan JSON contract — every field `preflight` emits
(`waves`, `waves_pending`, `concurrency`, the M14 keys):
`skills/council/invocation-contract.md` § Investigation plan JSON.


## Step 2.5: Execution-path routing (CDV-196)

Opt-in detection (true iff either condition holds):

| Input | Workflow path? |
|-------|----------------|
| no `--workflow`, `COUNCIL_WORKFLOW` unset/0 | **No** — Task path (Steps 3–4 below) |
| `--workflow` present | **Yes** if probe ok |
| `COUNCIL_WORKFLOW=1` | **Yes** if probe ok |
| opt-in + probe fail | **No** — fallback Task path |
| opt-in + `council_tier=light` (Step 1.5) | **No** — fallback Task path, own notice |

The Workflow execution path is `full`-only (SPEC-013 § Execution-path scope).
A `light` run takes the **existing** transparent-fallback seam below rather
than silently upgrading itself to `full` or forking tiering into
`workflow.js`. It emits its own notice — reusing CDV-196's
`Workflow unavailable` string would be false here, because the tool *is*
available and only the tier is unsupported.

```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
USE_WORKFLOW=0
# This fence is a new shell. Parse --workflow and --council-tier here.
# The user's arguments arrive as the text trailing this skill's invocation.
# Copy them verbatim into the quoted heredoc body (skill-lint C9): a Bash-tool
# fence is a fresh shell with no positional arguments.
read_args() {
  cat <<'__A__'
<user-arguments>
__A__
}
ARGS=$(read_args)
set -f; set -- $ARGS; set +f
_COUNCIL_WORKFLOW_FLAG=0
COUNCIL_TIER=""
for _a in "$@"; do
  case "$_a" in
    --workflow) _COUNCIL_WORKFLOW_FLAG=1 ;;
    --council-tier=light) COUNCIL_TIER=light ;;
    --council-tier=full) COUNCIL_TIER=full ;;
  esac
done
if [ "${COUNCIL_WORKFLOW:-}" = "1" ]; then
  _COUNCIL_WORKFLOW_FLAG=1
fi
if [ "$_COUNCIL_WORKFLOW_FLAG" = "1" ]; then
  USE_WORKFLOW=1
fi
if [ "$USE_WORKFLOW" = "1" ]; then
  PROBE=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/workflow-probe.sh)
  if ! bash "$PROBE"; then
    echo "council: Workflow unavailable; falling back to engine.sh" >&2
    USE_WORKFLOW=0
  fi
fi
# Tier-driven fallback. Distinct from the availability notice above —
# the Workflow tool is available; only council_tier=light is unsupported there.
# COUNCIL_TIER was set in this fence from --council-tier.
if [ "$USE_WORKFLOW" = "1" ] && [ "${COUNCIL_TIER:-full}" = "light" ]; then
  echo "council: council_tier=light unsupported on the Workflow path; falling back to engine.sh" >&2
  USE_WORKFLOW=0
fi
```

`COUNCIL_TIER` is assigned in Step 2, from `$COUNCIL_TIER_FLAG` (Step 0.5's
already-validated `--council-tier` value) — the same variable passed to
`engine.sh preflight --tier`; unset means no `--council-tier` was supplied,
i.e. an ungraded `full` run.

When `USE_WORKFLOW=1`, drive the tribunal via `skills/council/workflow.js`
(Workflow tool / `agent()` schema steps). Pass the same scope payload as JSON
args (`scope`, `claim`/`scope_arg`, `task_id`, `input_text`, `raw_artifacts`,
`concurrency` — the Step 0.5 § 0.5.1 value, omitted when the flag was not
given, …). The script runs `engine.sh preflight` + phases + `engine.sh finalize`
internally — **skip Steps 3–4 Task spawns**. Protocol:
`skills/council/phases-blind.md` § Workflow execution path.

Both paths read the cap from the plan, never from the args: preflight writes
`plan.concurrency`, so `workflow.js` chunking and the Task-path spawn fences
resolve to the same number (SPEC-013 § Spawn concurrency cap, Task/Workflow
parity).

On Workflow dispatch error after a green probe (tool missing mid-session),
print the same stderr one-liner and continue with the Task path below.
Fallback is never a degraded report.

When `USE_WORKFLOW=0`, continue with Step 3 (Task path).


## Step 3: Drive the council tribunal phases

Read the investigation-plan JSON from `$PLAN_FILE`. The interpreting Claude
executes the phases below, spawning Task subagents as specified. All subagent
spawns for a given phase must be issued in a single message (parallel
execution). (Skipped when Step 2.5 selected Workflow.) With a Spawn concurrency
cap set, "single message" means one message per batch of `plan.waves[]` at the
wave-plan-enforced phases (2, 2.5) — `skills/council/spawn-contract.md`
§ Wave-plan iteration. Execute each phase from its stage file, in order:
Phases 1 → 1.5 → 2 (`phases-0-2.md`), Phase 3 (`phases-4-5.md`), Phase 2.5
(`phases-blind.md`), Phases 4 → 5 (`phases-4-5.md`), then Step 4 finalize,
Step 5 summary and Step 6 struck-line warning (`phases-6-7.md`).

**Model pins (SPEC-037 + SPEC-042):** protocol home is `skills/council/model-map.md`
§ Model pins, routed from `skills/council/SKILL.md`. Every covered spawn block
below carries an explicit `model` — an empty Model map is **not** an omit at
council sites (SPEC-042 M1/M2):

- **P1 — map-resolved:** Phase 2 `finder`, its named fallback `ic5`, the Phase 3
  specialist's named roster, Phase 5 `council-judge`. Same fence for later
  spawns of that agent; do not paste full PDH at every later spawn of the same
  role. Non-empty stdout → that `model`. Empty stdout → the role's SPEC-003
  § Tier-default alias: `finder`/`ic5` → `sonnet`, `council-judge` → `opus`,
  Phase 3 `devops`/`qa` → `sonnet`, `ds`/`pm` → `opus`. NEVER `""`, NEVER omit.
- **P2 — scribe-class pin:** Phase 1 extractor, Phase 2.5 cross-reviewer, Phase 3
  classifier, Phase 4 prosecutor/advocate, and the `--blind` waves are tool-less
  and spawn `dev-team:council-scribe` (`tools: ""`), not `ic4` or `ic5`; each
  pins the literal `model: sonnet` (maintainer ruling 2026-11-18; no resolver
  call, no map key). The unnamed `general-purpose` / `"Explore"` fallbacks pin
  the same `sonnet`. Phase 4 is the one sanctioned exception: its `sonnet` is a
  default the § Phase 4 consumer clause may escalate to `opus` (SPEC-042 M5) —
  no other P2 site reads that variable.

A host-rejected `model` retries once with the sibling alias, never by omitting
`model` (SPEC-042 M4; per-site prose). Mapping `council-judge` or
`council-scribe` MUST NOT add tools.


## Invariants (non-negotiable)

These invariants apply to every preset and every phase. Breaking any of them
is a bug.

- **Blindness.** Investigators, Prosecutor, Devil's Advocate, and the
  Domain Specialist MUST receive raw artifacts only (files, logs, diffs,
  plan text) — never prior assistant narrative, never prior verdicts, never
  a paraphrase. (SPEC-013 § Output Shapes)
- **Evidence-or-silence.** Every claim, finding, verdict, prosecutor line,
  and advocate line MUST be backed by an investigator `tool_use_id`. Lines
  without one MUST be struck. Struck lines MUST appear in the report audit
  trail — never silently dropped. (SPEC-013 § Engine Architecture)
- **Judge cannot run tools.** Phase 5 routes to `agents/council-judge.md`,
  whose YAML frontmatter declares `tools: ""`. The empty allowlist is
  structurally enforced by the agent file — the engine does not attempt a
  per-invocation override. (SPEC-013 § Council tiering)
- **Explicit model pin on every covered spawn.** Phases 1, 2 (incl. the named
  fallback chain), 2.5, 3, 4, 5 (incl. the judge parts), and the `--blind`
  waves each pass an explicit `model`: P1 roles resolve through the Model map
  with the SPEC-003 § Tier-default alias as the empty-map floor (never `""`,
  never omitted at council sites); tool-less scribe-class roles pin the literal
  `sonnet`. A host-rejected model retries once with the sibling alias — never
  by omitting `model`, never combinatorial. Protocol home:
  `skills/council/model-map.md` § Model pins. (SPEC-042 M1/M2/M4)
- **Queueing is not a spawn failure.** Under a Spawn concurrency cap
  (`plan.concurrency`), overflow waits in later batches: batching MUST NOT set
  `verification_mode: self-verified` and MUST NOT emit
  `self-verified — refuters unavailable` — that marker belongs to an unusable
  spawn only (CDV-199). Nothing drops: the completed spawn count equals the
  intended count. Blindness holds under batching because a batch MUST NOT
  observe sibling-batch output. With `waves[]` the plan carries those batch
  boundaries, so no fence invents one (CDT-594). Unset cap = one wave,
  unchanged spawn fences;
  the report frontmatter is the only addition (`concurrency: "unbounded"`).
  (SPEC-013 § Spawn concurrency cap, CDT-573)
- **Tool_use_id required on every claim/finding line.** Missing = struck.
  This is how "evidence-or-silence" is mechanized. (SPEC-013 § Engine Architecture)
- **Atomic index writes.** `.claude/council/index.json` is updated via
  tmp+rename under `flock`, delegated to `skills/council/index-writer.sh`.
  A concurrent reader (the TaskCompleted hook) MUST never observe a partial
  write. (SPEC-013 § Council tiering)
- **Output shape branching.** `verdict[]` and `finding[]` are first-class;
  every preset MUST declare exactly one. Phase 5 output, Phase 6 report
  template, Phase 7 feedback memory, and the TaskCompleted gate all branch
  on this field. (SPEC-013 § Engine Architecture)
- **Pure auditor.** The council MUST NOT propose fixes, MUST NOT modify
  files, MUST NOT audit user-authored claims, MUST NOT run automatically on
  every session or commit. (SPEC-013 § Council tiering)
- **No persistent council roles.** Investigators, Prosecutor, and Advocate are
  ephemeral prompt-template variants injected into Task-tool subagent
  invocations, not entries in `agents/`. Phase 3 Domain Specialist reuses an
  existing team agent (`devops`/`ds`/`qa`/`pm`) as an investigator for one
  claim — still ephemeral for the run, not a new council agent file. Persistent
  council agent files are `council-judge` (Phase 5) and `council-scribe`
  (tool-less extractor, classifier, prosecutor, advocate, cross-reviewer,
  quorum analyst). (SPEC-013 § Command Shape & Scope)


## Load protocol

Stage bodies live in this directory — this file is the router. Read **only the
current stage**; do not read every stage file up front.

1. Once per run: run the PDH stanza fence in `model-map.md` § Investigator
   spawn (prints `PDH=<root>` to stderr); every later fence carries the root
   for reuse (the `PDH:-<PDH>` carry form) — re-run that fence first when the
   carried root is not held.
2. Resolve and read the stage file for the section you are executing:
   `STEP=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/<stage>)`.

| Section | File | What |
|---------|------|------|
| Model pins (SPEC-037 + SPEC-042) | `model-map.md` | P1 spawn fences (`finder` / `ic5` / Phase 3 specialist / `council-judge`) with the Tier-alias floor; P2 scribe-class `sonnet` pin; sibling-alias host-reject retry |
| Invocation Contract | `invocation-contract.md` | CLI arguments, presets, task-id resolution |
| Spawn contract line + wave plan | `spawn-contract.md` | Canonical AC8 sentence + substitution, placement, and unset rules; Scope — enforcement tier of every site; the one copy of the batch iteration and of the emitter's fail-closed rule (cited by every fleet fence) |
| Phases 0–2 | `phases-0-2.md` | Intake, claim extraction + dispatch driver, wave-plan emission (§ Phase 1.5), parallel investigation driver + protocol, spawn-failure degradation |
| Workflow + blind path | `phases-blind.md` | workflow.js execution path, `--blind` protocol + B0–B7 driver + lens library, blind cross-review (Phase 2.5) protocol + driver |
| Phases 3–5 | `phases-4-5.md` | Domain specialist, prosecution & defense, judgment — protocol + Task-path dispatch drivers |
| Phases 6–7 + finalize | `phases-6-7.md` | Report & persistence, learning loop, strike enforcement, Step 4 finalize / Step 5 summary / Step 6 drivers, error table, rules |
| Schemas | `schemas.md` | Flavor file schema, prompt template schema + documented variables table |
| Reference | `reference.md` | Engine overview, tier-grading procedure §§ 1.5.2–1.5.5, SPEC-013 traceability table, interaction with other components, failure modes, deferred backlog |

## Traceability: SPEC-013 MUST → section

The full MUST → section table lives in `reference.md` § Traceability:
SPEC-013 MUST → section (it names sections across all stage files). Every
MUST in SPEC-013 traces to a section there; a new SPEC-013 MUST with no
named section is a bug in the named stage file — update it to cover the MUST.

