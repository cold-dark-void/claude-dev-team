---
name: model-map
description: |
    Per-agent Model map: resolve a host model string or effort token
    from local, repo, and global JSON layers. Empty model stdout is
    the Tier default. Empty effort stdout is inherited effort. Local
    writer is write-model.sh; user Surface is /setup models.
    Agent-internal — not a user slash command.
user-invocable: false
---

# Model map

Map behavioral agents to host model strings and optional effort tokens.
Empty resolver stdout for a model means **Tier default** (shipped
`agents/*.md` frontmatter). Empty `--effort` stdout means **inherited
effort** (omit the Agent `effort` param). Tiers stay the SoT for role
capability intent (SPEC-003).

At a covered council/workflow spawn site, empty model stdout is **not** an
omit. See "Council sites: pinned, never omitted" under "Empty stdout = Tier
default".

## Paths

Three layers. Per-field first hit wins (local > repo > global > omit).
Model and effort resolve independently.

| Layer | Path | Git |
|-------|------|-----|
| local | `$MROOT/.claude/dev-team/models.local.json` | gitignored |
| repo | `$MROOT/.claude/dev-team/models.json` | committable; not shipped |
| global | `~/.claude/dev-team/models.json` | user home |

`$MROOT` is `git rev-parse --git-common-dir` then `dirname` (same rule as
`worktree-lib.sh`). Read only those files. Do not read a worktree copy, a
plugin-cache copy, or `DEVTEAM_MODEL_*`. Absent file: skip. Do not warn.

## Schema

JSON of the form
`{ "version": 1, "agents": { "<name>": "<model-string>" }, "effort": { "<name>": "<token>" } }`.

- Partial `agents` and partial `effort` are fine.
- Missing or unknown `version` is treated as `1`.
- Extra top-level keys are ignored.
- `agents` values stay non-empty strings. Do not put effort inside `agents`.
- `effort` is a sibling object. Do not bump `version` for effort.
- Optional top-level `concurrency` integer ≥ 1 is the **Spawn concurrency cap**
  (SPEC-037 M30). Do not bump `version` for it.

## Example

```json
{
  "version": 1,
  "agents": {
    "ic4": "grok-code-fast-1",
    "qa": "grok-4"
  },
  "effort": {
    "ic4": "high",
    "qa": "max"
  }
}
```

## Effort tokens

Closed allowlist after trim and lowercase: `low`, `medium`, `high`,
`xhigh`, `max`. No aliases. The resolver prints the lowercase token.

## Empty stdout = Tier default

Call `resolve-model.sh <agent>` as a subprocess via `plugin-dir.sh file`
(never `source`).

- Non-empty stdout → pass the trimmed string as the Agent `model` param.
- Empty stdout → omit `model` (do not pass `""`). Use the **Tier default**.
- Warnings go to stderr. Surface them. Do not abort spawn.

All layers absent and empty `agents` objects both yield empty stdout and no
warning.

A listed key with a bad value (null / non-string / empty) warns and falls
through to the next layer.

### Council sites: pinned, never omitted

The covered council/workflow sites take SPEC-042, not the omit path: the
whole `/council` tribunal (Phase 1, 2 and its named fallback chain, 2.5, 3,
4, 5 including the bundle-cap judge parts, and the `--blind` wave) plus the
five `skills/council/workflow.js` `safeAgent` sites. There, empty stdout
passes an alias — it never omits `model`. This overrides the omit path of
M13 ∪ M16 at those sites only.

Two pin classes cover every spawn there (SPEC-042 M2):

- **P1 — map-resolved role.** `finder`, `council-judge`, the Phase 2 named
  fallback `ic5`, and the Phase 3 specialist roster (`devops`, `ds`, `qa`,
  `pm`) resolve through `resolve-model.sh` as usual. Non-empty stdout → the
  `model` param, so the map still wins and the pin never fights
  `models.local.json`. Empty stdout → pass that role's **Tier default**
  alias: `sonnet` for `finder` / `ic5` / `devops` / `qa`, `opus` for
  `council-judge` / `ds` / `pm`. MUST NOT pass `""`.
  `skills/council/model-map.md` carries the table; the suite keeps it equal
  to SPEC-003 § Tier table (SPEC-042 M7).
- **P2 — scribe-class role.** A tool-less `council-scribe`-class role
  (Phase 1 extractor, Phase 2.5 cross-reviewer, Phase 3 classifier,
  Phase 4 prosecutor/advocate, the `--blind` reviewers and quorum analyst)
  pins the literal `model: sonnet` by policy (maintainer ruling
  2026-11-18). The Task-path scribe spawn keeps this literal — no resolver
  call at that spawn. As of CDT-654 `council-scribe` is mappable: the
  Workflow-path scribe sites in `skills/council/workflow.js` resolve through
  the P1 fence, and this `sonnet` is their floor (a map key wins; the plugin
  ships none).
  This pin is exempt from the Tier-table equality — it deliberately differs
  from the `agents/council-scribe.md` frontmatter value (`opus`).

**Host-reject retry at a covered site (SPEC-042 M4).** A spawn failure
attributed to the `model` param retries **once** with the sibling alias —
the Tier default (P1) or `sonnet` (P2), chosen at pin time — and warns
exactly:

`model-map: host rejected model '<string>' for <agent>; retrying with sibling alias '<alias>'`

MUST NOT omit `model` on that retry, MUST NOT derive the alias from the
rejected string, MUST NOT combinatorial-retry. A P2 pin already equals its
sibling alias, so a P2 site performs no retry and no warn on a
model-attributed reject — it degrades per the site's existing failure path
(SPEC-042 M4). Outside the covered set, the M14 retry-omitting-`model` path
above stands unchanged.

Effort is unchanged at these sites: `resolve-model.sh --effort` still omits
on empty stdout, and `skills/council/workflow.js` stays effort-free
(SPEC-037 F1, SPEC-042 M8).

## Empty stdout = inherited effort

Call `resolve-model.sh --effort <agent>` as a subprocess via
`plugin-dir.sh file` (never `source`). Flag-first: `--effort` is argv[1].

- Non-empty stdout → pass the token as the Agent `effort` param.
- Empty stdout → omit `effort` (do not pass `""`). This is **inherited effort**.
- Warnings go to stderr. Surface them. Do not abort spawn.

All layers absent and empty `effort` objects both yield empty stdout and no
warning.

A listed `effort` key with a bad value (null / non-string / empty / not in
the allowlist) warns and falls through to the next layer. `effort` present
but not an object: skip effort on that layer; still resolve `agents`.

Per-field first-hit: local > repo > global > omit (**inherited effort**).
Independent of the model winner.

Light Step 8 `@ic4` omit-path still passes `effort: low`. A non-empty map
token wins over that default.

If spawn fails because of the `effort` param, retry once omitting effort
and warn
`model-map: host rejected effort '<token>' for <agent>; retrying with inherited effort`.
Light `@ic4` retry uses `effort: low`. Do not combinatorial-retry with model.

## omp host adaptation

Under **omp** (oh-my-pi) the spawn call carries no `model`/`effort` param
and `agents/*.md` frontmatter `model:` is ignored for subagent spawns
(the child resolves `modelRoles.default`). Facts probe-verified on omp
19.3.0, 2026-11-30; the full host fact set is
`docs/internal/omp-host.md`. Route fence output through the host seams:

- Non-empty `resolve-model.sh <agent>` stdout → merge a record entry
  `{"<agent>": "<model-string>"}` into `task.agentModelOverrides`
  (`omp config set task.agentModelOverrides`) **before** the spawn.
- Empty stdout → write no key; the session default stands.
- Preset aliases (`opus` / `sonnet` / `fable`, the Tier-default aliases)
  are accepted as record values and resolve through the host's
  `modelPresets`.
- `write agent://<id>/model` is **not** the model seam: it takes a
  task-agent kind only, not a model string.

Validate the fence string, then merge the record — the slug check is the
validation step on this path (`write-model.sh` enforces it on the writer
path; the seam path bypasses that):

```
SLUG=$(/bin/bash "$PDH/skills/plugin-dir.sh" file skills/model-map/slug-grammar.sh)
bash "$SLUG" --check "$MODEL" || { echo "model-map: refusing model '$MODEL' for $AGENT" >&2; exit 64; }
```

The merge is **MANDATED through jq** — never string-concatenate the JSON.
A model string containing quotes or braces can otherwise write entries
for other agents; the resolver's value gate rejects whitespace and
control characters only, so quotes and braces reach this step:

```
AGENT=pm MODEL=opus   # placeholder: the resolve fence above supplies both
SNAPSHOT=$(omp config get task.agentModelOverrides)   # keep for the run-end restore
MERGED=$(omp config get task.agentModelOverrides | jq -c --arg a "$AGENT" --arg m "$MODEL" '. + {($a): $m}')
omp config set task.agentModelOverrides "$MERGED"
# ... spawn; at run end restore the snapshot:
omp config set task.agentModelOverrides "$SNAPSHOT"
```

**Global-scope wart.** The key lives only in the user-global layer
`~/.omp/agent/config.yml` — `omp config set` has no project scope for it
(`--scope` is list-only). The write affects every omp project's spawns
for those agents. Snapshot the pre-existing record before the first
write and restore the snapshot at run end. Restoring `{}` is correct
only when no record existed: when one did, restore that snapshot —
restore-to-empty clobbers user state.

**Effort seam.** Fence `--effort` stdout → post-spawn
`write agent://<id>/effort <token>` on the live child (tokens snap to
supported levels; no per-agent effort config key exists — global
`defaultThinkingLevel` only). The task-spawn `effort` wire property
requires `task.enableEffort=true`, default off on omp. Empty stdout →
inherited effort, no write.

**Host-reject retry (SPEC-042 M4).** At a covered council/workflow site,
on a spawn failure attributed to the model pin on omp, retry once with
the sibling alias merged into the record (the alias fixed at pin time),
respawn, and warn with the canonical M4 string. MUST NOT omit on that
retry. P2 sites perform no retry — existing rule, unchanged.

Pointer discipline: this section is the one full text. Every other site
carries one line pointing here.

## Spawn concurrency cap

Call `resolve-model.sh --concurrency` as a subprocess via
`plugin-dir.sh file` (never `source`). Flag-first: `--concurrency` is
argv[1]. No agent argument. Extra argv after the flag is ignored.

- Non-empty stdout → the cap integer `N`.
- Empty stdout → **unbounded** (absent / `null` / `""` in every layer).
- Invalid stored map value (non-integer, < 1, string, bool, array, object) →
  exit 64 + stderr warning. Invokers treat 64 as preflight failure; never run
  silently unbounded. There is no upper ceiling.

First-hit per layer: local > repo > global > unbounded. Unparseable JSON
skips that whole layer. Independent of the model and effort winners.

The named-roster paths stay isolated: `resolve-model.sh <agent>` and
`resolve-model.sh --effort <agent>` ignore any top-level `concurrency` key,
valid or invalid (exit 0, model emit). A trailing
`resolve-model.sh <agent> --concurrency` is extra argv on the model path.

Surfaces merge flag, env, and map through one helper — never paste the
precedence into a command:

```
resolve-concurrency.sh [--flag <N>]
```

Precedence: `--flag N` > `COUNCIL_CONCURRENCY` > `resolve-model.sh
--concurrency`. An empty-string env counts as unset. Stdout: integer or
empty (unbounded). Exit 0, or 64 on an invalid flag/env value (usage on
stderr) or an invalid stored map value (the map's 64 propagates). Subprocess
CLI via `plugin-dir.sh file`, never `source`. Read-only.

The map layer is written by `write-model.sh set-concurrency <N>` and cleared
by `unset-concurrency` (local file only). `/setup models` passes both through.

## Warn, never block (`qa` / `council-judge`)

A valid model string or effort token for `qa` or `council-judge` is
emitted. The resolver also warns once:

`model-map: override for adversarial role '<name>' is allowed and may weaken the gate`

Do not block, drop, or substitute the **Tier default** (model) or
**inherited effort** (effort). Empty effort stdout for those roles does
not emit this warning.

## Spawn-surface coverage

Named-roster Agent spawns honor the Model map (SPEC-037 M13 ∪ M16). Each
site also runs `resolve-model.sh --effort` for the same agent:

- `/orchestrate` steps 4 / 6 / 8 / 9 / 10, plus post-approve-polish (`ic4`) and
  ci-watch fixer (`ic5`)
- `/kickoff` — Step 2 `@pm` / `@tech-lead` / `@finder` (Codebase Explorer),
  Step 3 feed-back `@pm`, Step 5 / 6 `@tech-lead`
- `/epic` — A.2 `@pm` / `@tech-lead` only (Mode E reuses A.2)
- `/debug ticket` — premise `debugger`, implement `--agent ic4|ic5`, refuters `qa`
- `/council` — the whole tribunal (SPEC-042 M1): Phase 1 extractor, Phase 2
  `finder` and its named fallback chain, Phase 2.5 cross-reviewer, Phase 3
  classifier + specialist, Phase 4 prosecutor/advocate, Phase 5
  `council-judge`, and the `--blind` wave. Every spawn is pinned — P1 or P2.
- `/bug-hunt` — S1 unconstrained / lens / quorum `finder` and S2 investigators
  `finder`

Resolve the agent actually spawned. Named fallback `ic5`→`ic4` resolves
`ic4` (pre-CDT-230 sites still on `ic5`, e.g. `/orchestrate`, `/kickoff`).
`finder`/`debugger` spawns fall back to `ic5` on host-reject (CDT-230),
never `ic4`. Empty model stdout = **Tier default**. Empty effort stdout =
**inherited effort**. At a council/workflow covered site the model rule is
the alias floor, not the omit — see "Council sites: pinned, never omitted".

**Omit the fence (non-council sites only):** kickoff Step 4b verifier;
unnamed / `general-purpose` / Explore; `/handoff` miner
(`HANDOFF_MINER_MODEL`); `/memory validate`; `/retro`.
Direct `@agent` / chat stays on frontmatter.
The council sites and `skills/council/workflow.js` left this list (CDT-641;
SPEC-042 M2/M3): the omit path now applies only to the M13 ∪ M16 sites
outside the covered set.
"Omit the fence" means these stay outside the named-roster model-map — it
does not mean unpinned. `/handoff`'s chunk-summarizer/annotation spawns,
`/retro`'s friction-analysis spawn, and `/memory validate`'s claim-extractor
/ investigator / pair-judge spawns hardcode `model: haiku` directly in their
own command/skill file (bounded rubric work, command-enforced output
validation catches malformed results). The miner spawn is the one
intentional session-tier-inherit case among these.

## Local writer

`write-model.sh` is a subprocess CLI (never `source`). It writes **only**
`$MROOT/.claude/dev-team/models.local.json`. It does not write repo
`models.json` or `~/.claude/dev-team/models.json`.

```
write-model.sh list
write-model.sh set <agent> <string>
write-model.sh unset <agent>
write-model.sh set-effort <agent> <token>
write-model.sh unset-effort <agent>
write-model.sh set-concurrency <N>
write-model.sh unset-concurrency
```

- `list` — print the 12 mappable agents with the winning resolved model
  (calls `resolve-model.sh`; empty → `Tier default`) and the winning
  resolved effort (calls `resolve-model.sh --effort`; empty → `inherited`)
  plus the local path. Prints one `concurrency: <N>` line (or
  `concurrency: unbounded`) from `resolve-model.sh --concurrency`. Warns
  per mapped slug whose prefix is unrostered (M37), then prints one
  `known prefixes:` line. Read-only.
- `set` — merge `{version:1, agents:{...}}`. Create parent dirs. Trim.
  Empty after trim or unknown agent → exit 64. Slug grammar violation →
  refuse, exit 64, no write; unrostered prefix → write with a warn (M37).
  `qa` / `council-judge` allowed + M9 warn on stderr. Unparseable existing
  local → refuse, exit 1. Does not drop `effort`, `concurrency`, or extra
  top-level keys.
- `unset` — delete that agents key. Missing key is OK. Unknown agent → 64.
  Unparseable existing → refuse, exit 1. Does not drop `effort` or
  `concurrency`.
- `set-effort` — trim+lowercase, then allowlist `low|medium|high|xhigh|max`.
  Store the lowercase token. Empty / invalid token or unknown agent →
  exit 64. `qa` / `council-judge` allowed + M9 warn. Does not drop `agents`
  or `concurrency`.
- `unset-effort` — delete that effort key. Missing key is OK. Unknown
  agent → 64. Unparseable existing → refuse, exit 1. Does not drop `agents`
  or `concurrency`.
- `set-concurrency <N>` — write the top-level `concurrency` integer (M34).
  `N` after trim must be an integer ≥ 1. Validation calls
  `resolve-concurrency.sh --flag <N>` — the one grammar — in a subshell with
  `COUNCIL_CONCURRENCY` cleared, so the check is grammar-only and no layer
  leaks in. Invalid → exit 64 + usage and no write. No
  agent argument. Create parent dirs. Does not drop `agents`, `effort`, or
  extra top-level keys. Unparseable existing local → refuse, exit 1.
- `unset-concurrency` — delete the top-level `concurrency` key. Missing key
  is OK (exit 0). No arguments. Unparseable existing → refuse, exit 1.
  Does not drop `agents` or `effort`.

Call via `plugin-dir.sh file`. `jq` is required for every write verb
(`set`, `unset`, `set-effort`, `unset-effort`, `set-concurrency`,
`unset-concurrency`).

## Slug validation (M37, CDT-603)

`slug-grammar.sh` is the one model-slug grammar + prefix roster seam
(subprocess CLI, never `source`, read-only):

```
slug-grammar.sh --check <slug>
slug-grammar.sh --roster
```

`--check` exits 0 (well-formed, prefix known — a bare slug is always
known), 2 (well-formed, prefix not in the roster; warn class), 1
(malformed; reject class), or 64 on bad argv. Grammar: 1–120 characters
of `[A-Za-z0-9._:+~-]` segments, at most two segments joined by one `/`;
no leading, trailing, or doubled slash.

The roster is the built-in prefix list plus the operator extension
`$MROOT/.claude/dev-team/model-prefixes.local.json`
(`{"prefixes": ["acme", …]}`, gitignored, shared across worktrees). An
unparseable extension warns and is ignored. A new host family belongs in
the extension file — the built-in list is a baseline, and the host is the
real spawn gate, so class 2 always writes with a warn and only class 1
refuses.

## `/setup models`

Not doctor-gated. Bare `/setup models` → `write-model.sh list` (model +
effort + the concurrency cap). `set` / `unset` / `set-effort` /
`unset-effort` / `set-concurrency` / `unset-concurrency` pass through.
Unknown `/setup` sub still prints usage and does not mutate; `models` is a
known sub.

`/adjust-agent <agent> --model <string>` → `write-model.sh set`.
`/adjust-agent <agent> --model-unset` → `write-model.sh unset`.
`/adjust-agent <agent> --effort <token>` → `write-model.sh set-effort`.
`/adjust-agent <agent> --effort-unset` → `write-model.sh unset-effort`.
Parse those flags before a directives prompt. `--model` and `--effort` MAY
appear together; each write touches only its field. `council-judge` is
mappable. Dashboard (7 behavioral agents) adds an Effort column
(`inherited` when empty).

## `/doctor` `models.map`

Group `config`. No map files at any of the three layer paths → SKIP. Valid
present files → PASS. Unparseable / bad agents / unknown key / `jq` missing
→ WARN (never FAIL). `qa` / `council-judge` in `agents` or `effort` → WARN
(M9). `--fix` does not rewrite the map.

A present file with only `effort` (no `agents`) is present → validate
effort (do not SKIP). Effort keys must be mappable. Values must be
`low|medium|high|xhigh|max` after trim+lowercase. Unparseable / `effort`
not an object / bad effort value / unknown effort key → WARN (never FAIL).

## Related

- SPEC-037 — Per-agent Model map
- SPEC-042 — Council model-pin fence (covered sites, pin classes, sibling retry)
- SPEC-003 — Tier default roster
- SPEC-005 — `/setup models` dispatch
- SPEC-022 — `models.map` doctor check
- SPEC-009 — light Step 8 `@ic4` omit-path `effort: low`
