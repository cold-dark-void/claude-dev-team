# SPEC-037: Per-agent Model map

**Status**: ACTIVE
**Category**: core
**Created**: 2026-08-26
**Covers**: `skills/model-map/` (`resolve-model.sh`, `write-model.sh`, `test.sh`, `write-model-test.sh`, `effort-test.sh`, `spawn-site-test.sh`, `SKILL.md`), `skills/setup/SKILL.md` (`/setup models`), `skills/adjust-agent/SKILL.md` (`--model` / `--model-unset` / `--effort` / `--effort-unset`), `skills/doctor/doctor.sh` (`models.map`), `skills/orchestrate/steps/04-kickoff.md`, `skills/orchestrate/steps/06-design.md`, `skills/orchestrate/steps/08-execute.md`, `skills/orchestrate/steps/09-review.md`, `skills/orchestrate/steps/10-qa.md`, `skills/post-approve-polish/SKILL.md`, `skills/ci-watch/SKILL.md`, `skills/kickoff/SKILL.md`, `skills/epic/SKILL.md`, `skills/debug/SKILL.md`, `skills/fix-ticket/SKILL.md`, `skills/council/SKILL.md`, `skills/bug-hunt/SKILL.md`, `.gitignore`

## Overview

The **Model map** maps behavioral agents to host model strings across three
JSON layers (local, repo, global). A resolver CLI emits the string (or empty).
Named-roster Agent spawn sites (M13 `/orchestrate` plus M16 remaining
surfaces) pass a non-empty result as the Agent `model` param. Empty stdout
means **Tier default** (shipped `agents/*.md` frontmatter). Tiers stay the SoT
for role capability intent (SPEC-003). A sibling top-level `effort` map
(CDT-229) maps the same agents to a closed token set. Empty `--effort`
stdout means **inherited effort** (omit the Agent `effort` param). A
local-only writer (`write-model.sh`) backs `/setup models` and
`/adjust-agent --model` / `--effort`. `/doctor` check `models.map` is
WARN-never-FAIL. Direct `@agent` overlay is out of scope (Option B).

**The effort half (M22–M29) is in force (CDT-229).** `resolve-model.sh --effort`
and `write-model.sh set-effort` are the contract. F1 records a 2026-08-30
Claude Code Agent-tool gap. That gap does not make the map a no-op, so this
package does not delete the surface. A deletion would change behavior and
the catalog bump for WP 5-06 is patch.

## Host capability findings

Verified 2026-08-30 against Claude Code `2.1.236` on Linux. Method: capture
the outbound `POST /v1/messages` body through a local forwarding listener,
then read `output_config.effort`. Re-verify before you apply these findings
to another host or another version.

| Substrate | Per-agent effort | Reaches a `dev-team:*` spawn |
|-----------|------------------|------------------------------|
| Plugin `agents/*.md` frontmatter | Works | Yes |
| Project `.claude/agents/<name>.md` | Works | No — bare name only |
| `--agents` JSON flag | Works | No — bare name only |
| `settings.json` `agents` key | Does not exist | No |
| `settings.json` `effortLevel` | Session-wide only | All agents at once |
| Agent tool `effort` param | **Does not exist** | No |
| Workflow `agent()` `opts.effort` | Documented; not tested | Workflow scripts only |
| Frontmatter with no `effort:` key | Inherits session `effortLevel` | Yes |
| `model:` + `effort:` together in one file | Both apply independently | Yes |

- **F1 — No Agent `effort` param.** The Agent tool input schema carries
  `subagent_type`, `prompt`, `description`, `model`, `name`, `isolation`,
  `mode`, `run_in_background`, and `team_name`. It carries no `effort`.
  M27 and M28 therefore describe a param that the host does not accept.
  The shipped effort map computes a token that reaches nothing.
- **F2 — `model` param works.** The model half (M13 ∪ M16) is sound.
  A mapped model composes with frontmatter effort.
- **F3 — Frontmatter effort works for subagents.** An `effort:` key in
  `agents/*.md` sets `output_config.effort` on the subagent request.
  Verified for a plugin-shipped agent and for a project agent, with a
  matched `low` / `max` control pair.
- **F4 — Frontmatter effort does not work for a main session.** Under
  `--agent <name>`, the session effort wins. The `model:` key still applies.
  This path is not used by roster spawns.
- **F5 — The loader validates `effort:`.** Valid values are `low`,
  `medium`, `high`, `xhigh`, `max`, or an integer. A bad value logs
  `Agent file <path> has invalid effort '<value>'`.
- **F6 — Namespaced spawns ignore user overrides.** A bare agent name
  resolves to a project file before a plugin file. A namespaced
  `<plugin>:<name>` always resolves to the plugin file. All roster spawn
  sites pass namespaced types. No user-side substrate can change their
  effort.

- **F7 — Omitted `effort:` inherits the session's `effortLevel`.** A
  subagent whose frontmatter carries no `effort:` key takes the operator's
  `.claude/settings.json` `effortLevel`, not a fixed default. Verified with
  a `settings.json` `effortLevel: "high"` control: both the main session and
  a no-effort-key subagent returned `"effort":"high"`. This is the
  project-wide depth lever F6 leaves available — it moves every agent at
  once, not one agent at a time.
- **F8 — `model:` and `effort:` compose in one file.** Both keys set
  independently on the same subagent request; neither key's presence
  changes how the other resolves. Verified with `model: claude-sonnet-5` +
  `effort: xhigh` on one agent file: the request carried both values
  unmodified. This is the combination every roster agent ships in Option A
  — a pinned model with a pinned effort in the same frontmatter block.

**Decision (Option A).** Ship effort as tier defaults in `agents/*.md`
frontmatter. Retire per-agent effort as a configurable surface. F6 makes
frontmatter the only substrate that reaches a roster spawn. Per-project
effort tuning is not expressible on this host. Record that limit; do not
ship a control that silently does nothing. Tier values, the M12 / M29
amendment, and the surface retirement land as separate tickets.

## MUST

- **M1 — Path (AC1, AC2).** `$MROOT` MUST be `git rev-parse --git-common-dir`
  then `dirname` (same rule as `worktree-lib.sh`). The local layer MUST be
  `$MROOT/.claude/dev-team/models.local.json`. Repo `.gitignore` MUST list
  `.claude/dev-team/models.local.json` and MUST NOT list
  `.claude/dev-team/models.json`. Plugin update MUST NOT write, delete, or
  relocate those files. The resolver MUST NOT read a worktree copy or a
  plugin-cache copy. Layer files and precedence: M11.

- **M2 — Schema.** Each layer file MUST be JSON of the form
  `{ "version": 1, "agents": { "<name>": "<model-string>" } }`. Partial
  `agents` is fine. Missing or unknown `version` MUST be treated as `1`. Extra
  top-level keys MUST be ignored. A sibling top-level `effort` object is
  M22. A top-level integer `concurrency` is M30. Pre-CDT-573 readers MUST
  ignore the unknown `concurrency` key and keep resolving `agents` (forward-
  compat fixture). `agents` values MUST remain non-empty strings. MUST NOT store effort
  inside `agents` values. MUST NOT bump `version` for effort or concurrency.

- **M3 — Zero-config (AC3).** If every layer is absent or has an empty
  `agents` object (`{"version":1,"agents":{}}`), the resolver MUST print empty
  stdout for every agent and MUST NOT warn.

- **M4 — Emit (AC4, AC5, AC7).** A listed `agents.<name>` value MUST be a
  non-empty string after trim. The resolver MUST print that trimmed string on
  stdout as-is. Any host-accepted string is legal (no allowlist). Omitted
  names MUST print empty stdout. Stdout MUST be the model string or empty, with
  at most one trailing newline. Warnings MUST go to stderr only.

- **M5 — CLI (AC6, AC8).** Callers MUST invoke
  `bash skills/model-map/resolve-model.sh <agent>` as a subprocess via
  `plugin-dir.sh file` (never `source`). Implementation is bash + `jq`. No
  build step. Exit `0` on missing file, empty map, bad config, unknown agent
  name, and ignored internal keys. Exit `64` only when the `<agent>` argument
  is missing or empty. Extra argv after `$1` MUST be ignored. Usage line on
  stderr: `usage: resolve-model.sh <agent>`.
  `--concurrency` is a separate mode (M31): flag-first, no agent argument.
  Named-roster `resolve-model.sh <agent>` MUST remain byte-identical (stdout,
  stderr, exit) when a layer carries `concurrency`, including an invalid
  stored value — fail-closed 64 MUST NEVER abort a named-roster resolve.

- **M6 — Config-bad (AC10).** These cases MUST warn on stderr and exit `0`
  (never abort spawn): unparseable JSON; `agents` present but not an object;
  value null / non-string / empty-after-trim; `jq` absent. Unparseable JSON
  or non-object `agents` MUST skip that layer and continue. A listed key with
  a bad value MUST fall through to the next layer (MUST NOT freeze the Tier
  default while a lower layer has a string). If no lower layer supplies a
  string, stdout is empty. `jq` absent: empty stdout; MUST NOT read any layer.
  Locked stderr prefixes (path or name filled in):
  - `model-map: jq not found; using Tier default`
  - `model-map: unparseable JSON at <path>; using Tier default`
  - `model-map: agents is not an object; using Tier default`
  - `model-map: agents.<name> is not a non-empty string; using Tier default`

- **M7 — Unknown keys (AC11).** For every `agents` key that is not in the
  mappable set (M8), the resolver MUST warn
  `model-map: unknown agent key '<name>' ignored` on stderr and ignore that
  key (per layer). Other keys MUST still resolve.

- **M8 — Mappable set (AC12).** Exact lowercase names that MAY emit:
  `pm`, `tech-lead`, `ic5`, `ic4`, `devops`, `qa`, `ds`, `council-judge`,
  `finder`, `debugger`, `council-scribe`. `finder` and `debugger` join the set under CDT-230:
  both are named-roster spawn targets at M16 sites, so both MUST be mappable
  on the same terms as `council-judge` (mappable without being one of the 7
  behavioral agents). `resolve-model.sh distiller` and
  `resolve-model.sh project-init` MUST always print empty stdout. If those
  keys exist in the file, M7 still warns.
  An argv name outside M8 and those two internals is an unknown agent: empty
  stdout, exit `0`, stderr
  `model-map: unknown agent '<name>'; using Tier default`.
  The set lives in one helper, `skills/model-map/mappable-names.sh`
  (SPEC-039 M36): `--is NAME` exit 0/1, `--list` one name per line,
  `--internal-empty` the always-empty internals. `resolve-model.sh`,
  `write-model.sh` (guard plus `list` loop), and
  `skills/doctor/checks/models.sh` (`models.map` key validation) call that
  helper; a hand-copied case list anywhere else is a spec violation, not a
  cosmetic drift. `advisor` joins the set under SPEC-039 M36;
  `council-scribe` joins under CDT-654 (12 names) — the Workflow-path scribe
  sites resolve through the map fence and the P2 `sonnet` policy value survives
  as the fence floor (SPEC-042 M8).

- **M9 — Adversarial (AC13).** A valid string for `qa` or `council-judge` MUST
  be emitted. The resolver MUST also warn once
  `model-map: override for adversarial role '<name>' is allowed and may weaken the gate`.
  It MUST NOT block, drop, or substitute the Tier default.

- **M10 — Read-only (AC14).** The resolver MUST NOT create the file or any
  directory. MUST NOT mkdir or write.

- **M11 — Layers (AC15).** The resolver MUST read, in this order, at most
  these three files (same M2 schema). First hit wins per agent:
  1. local: `$MROOT/.claude/dev-team/models.local.json` (gitignored)
  2. repo: `$MROOT/.claude/dev-team/models.json` (committable; MUST NOT
     gitignore; the plugin MUST NOT ship a default)
  3. global: `~/.claude/dev-team/models.json` (`$HOME`)
  Absent file: skip that layer, MUST NOT warn. Unparseable JSON or `agents`
  present but not an object: M6 warn for that path, skip the layer, continue.
  Listed key with null / non-string / empty-after-trim: M6 warn, fall through
  to the next layer. Unknown keys: M7 warn per layer; other keys still
  resolve. Winning `qa` / `council-judge`: emit + M9 warn once. Internals
  argv (`distiller` / `project-init`): always empty (M8); those keys still
  M7-warn. MUST NOT read `DEVTEAM_MODEL_*` or any other env. MUST NOT mkdir
  or write (M10). `jq` absent: M6 warn, empty stdout, exit 0; MUST NOT read
  any layer. Per-agent **model** first-hit is this MUST. Per-agent **effort**
  first-hit is M25 (independent).

- **M12 — Frontmatter (AC16–AC18).** All 12 `agents/*.md` files MUST carry a
  `model:` and an `effort:` line whose values match the SPEC-003 § Tier table
  row for that agent. SPEC-003 is SoT for both columns; this spec MUST NOT
  restate the values. The **Model map** MUST NOT overlay or rewrite agent
  files — a mapped model is passed as the Agent `model` param at spawn time
  (M13 ∪ M16) and never written back to frontmatter (Option B). Direct
  `@agent` / chat stays on frontmatter. `council-judge` `tools: ""` MUST stay
  empty; mapping its model MUST NOT add tools. `finder` and `debugger` MUST
  carry `tools: Read, Grep, Glob, Bash, SendMessage`; mapping their model
  MUST NOT add `Write` or `Edit`.
  An `effort:` frontmatter key is REQUIRED, not forbidden. The prior
  prohibition described a substrate the host does not honour any other way:
  per § Host capability findings F3, frontmatter `effort:` is the only
  substrate that sets `output_config.effort` on a subagent request, and per
  F6 a namespaced `dev-team:*` spawn resolves to the plugin file, so no
  user-side substrate can reach it. F8 confirms `model:` and `effort:`
  resolve independently in one file. Effort is therefore a **shipped tier
  default**, not a runtime-routable field; the sibling `effort` map
  (M22–M28) does not reach a spawn and MUST NOT be treated as the SoT for
  any agent's effort.

- **M13 — Orchestrate wiring (AC19–AC21).** Before every named-roster Agent
  spawn listed below, the orchestrator MUST run the resolver for that agent
  (fresh shell; SPEC-002 PDH stanza verbatim; `plugin-dir.sh file`). If stdout
  is non-empty, pass it as the Agent `model` param. If empty, omit `model`
  (MUST NOT pass `""`). Surface resolver stderr to the user. Continue the
  pipeline. Sites:
  1. Step 4 light `@tech-lead`
  2. Step 4 standard `@pm` and `@tech-lead`
  3. Step 6 standard `@tech-lead`
  4. Step 8 light `@ic4`
  5. Step 8 standard `@<agent>` IC
  6. Step 9 `@tech-lead` review and IC rework (light single-pass included)
  7. Step 9.5 post-approve-polish (`ic4`) — `skills/post-approve-polish/SKILL.md` spawn
     template and the Step 9.5 pointer
  8. Step 10 standard `@qa`
  9. Step 8.5 / ci-watch fixer (`ic5`) — `skills/ci-watch/SKILL.md` cron
     spawn (`<PLUGIN>/skills/model-map/resolve-model.sh ic5`)
  Light paths that do not spawn (Step 6 second TL pass, Step 10 `@qa`,
  Step 9.5) are N/A. Unnamed / `general-purpose` (Step 4 light “or a general
  agent” when not `@tech-lead`) MUST omit the Model map (AC20).

- **M14 — Host-reject (AC22).** If Agent spawn fails and the failure is
  attributed to the model param (invalid / unknown / unsupported model), retry
  **once** with `model` omitted (Tier default) and warn
  `model-map: host rejected model '<string>' for <agent>; retrying with Tier default`.
  Other spawn failures MUST NOT be retried as a model fallback. MUST NOT probe
  the host for model validity. Precedent: SPEC-018 M3e host-reject → omit
  `model`. Whether Agent `model` overrides plugin-agent frontmatter is
  unverified; this retry is the fail-soft.
  **Scope (CDT-641).** This omit path covers the M13 ∪ M16 sites outside the
  council/workflow covered set (SPEC-042 M1/M3). At a covered site the retry is
  SPEC-042 M4: retry **once** with the sibling alias chosen at pin time and warn
  `model-map: host rejected model '<string>' for <agent>; retrying with sibling alias '<alias>'`.
  A covered site MUST NOT omit `model` on the retry, and MUST NOT derive the
  alias from the rejected string.

- **M15 — Static CI (AC23).** `skills/model-map/spawn-site-test.sh` MUST fail
  if any M13 ∪ M16 site’s committed template/prose lacks `resolve-model.sh`
  or M14 host-reject language (`retry once` and `host rejected`). Negatives:
  `commands/handoff.md` and `skills/handoff/` MUST NOT contain
  `resolve-model.sh`. Pattern: `skills/handoff/spawn-model-ac-test.sh`.

- **M16 — Remaining spawn surfaces (CDT-226).** Before every named-roster
  Agent spawn listed below, the orchestrator MUST run the resolver for that
  agent (fresh shell; SPEC-002 PDH stanza verbatim; `plugin-dir.sh file`;
  last fence line `printf '%s\n' "$MODEL"`). If stdout is non-empty, pass it
  as the Agent `model` param. If empty, omit `model` (MUST NOT pass `""`).
  Surface resolver stderr. M14 host-reject retry-once-omit applies. Resolve
  the agent actually spawned. Named fallback `ic5`→`ic4` resolves `ic4`.
  Unnamed / `general-purpose` / Explore MUST omit the fence. Sites:
  1. `/kickoff` (`skills/kickoff/SKILL.md`) — Step 2 `@pm`, Step 2
     `@tech-lead`, Step 2 `@finder` (Codebase Explorer), Step 3 feed-back
     `@pm`, Step 5 create-spec `@tech-lead`, Step 5 update-spec
     `@tech-lead`, Step 6 plan `@tech-lead`. MUST NOT fence Step 4b
     verifier.
  2. `/epic` (`skills/epic/SKILL.md`) — A.2 `@pm` and `@tech-lead` only
     (Mode E `--redecompose` reuses A.2 fences). No ICs.
  3. `/debug ticket` (`skills/fix-ticket/SKILL.md`) — Step 3 premise
     `debugger` (CDT-230; was `ic5`), Step 4 implement `--agent ic4|ic5`,
     Step 5 refuters `qa` (unchanged).
     `skills/debug/SKILL.md` cites that contract. No `full` / `patch` /
     `arch` named-roster spawns.
  4. `/council` — the whole tribunal (CDT-641; SPEC-042 M1). Fenced roles:
     Phase 2 investigators `finder` (CDT-230; was `ic5`), Phase 2.5
     cross-reviewers `finder` (CDT-230; was `ic4`), Phase 5
     `council-judge`. One Model map protocol section in
     `skills/council/SKILL.md`; `commands/council.md` points at it and
     contains one fence per role. Mapping `council-judge` MUST NOT add
     tools; mapping `finder` MUST NOT add `Write` or `Edit`.
     **The site list is widened (CDT-641, SPEC-042 M1).** Phase 1 extractor,
     the Phase 2 named fallback chain, Phase 2.5 cross-reviewers, Phase 3
     classifier and specialist, Phase 4 prosecutor/advocate, Phase 5 judge
     (including the bundle-cap parts), and the `--blind` reviewer wave with its
     quorum analyst are now fenced. The former MUST NOT ("MUST NOT wire Phase 1
     extractor, Phase 3 specialist, Phase 4 prosecutor/advocate, or `--blind`
     extra waves") is **inverted**: every one of those spawns carries an
     explicit model pin.
     **This site takes no omit path.** At the council sites the empty-stdout
     rule of this MUST is replaced (SPEC-042 M2): a map-resolved role passes its
     SPEC-003 § Tier-default alias when the resolve prints empty, and a
     tool-less `council-scribe`-class role pins the literal `sonnet` (maintainer
     ruling 2026-11-18). The M8 exclusion ends with CDT-654: `council-scribe`
     joins the mappable set, so a Workflow-path scribe site resolves through the
     map fence (a map key wins; the P2 `sonnet` survives as the fence floor),
     while the Task-path scribe spawn keeps the P2 literal `sonnet`. The plugin
     ships no scribe map key (SPEC-042 M8). M14's omit retry is replaced here by
     the SPEC-042 M4 sibling-alias retry.
  5. `/bug-hunt` (`skills/bug-hunt/SKILL.md`) — S1 unconstrained / lens /
     quorum `finder` and S2 investigators `finder` (CDT-230; both were
     `ic5`).
  Named fallback under CDT-230: a `finder` or `debugger` spawn that the host
  rejects falls back to `ic5` (SPEC-003 § Role split), and the fallback
  agent is the one resolved. The pre-existing `ic5`→`ic4` fallback applies
  only where `ic5` is still the named agent.
  MUST NOT wire: `/handoff` miner (`HANDOFF_MINER_MODEL`), `/memory
  validate`, `/retro`.

- **M17 — Skill doc (AC25).** `skills/model-map/SKILL.md` MUST document the
  three layer paths and precedence (local → repo → global → Tier default),
  schema, example JSON, empty = Tier default, warn-never-block for `qa` /
  `council-judge`, named-roster spawn-surface coverage (M13 ∪ M16), and the
  omit list (Step 4b, unnamed / `general-purpose` / Explore,
  `/handoff` miner, `/memory validate`, `/retro`). The list holds non-council
  sites only (CDT-641; SPEC-042 M2/M4): the covered council/workflow sites are
  not in it, and the doc states their two pin classes — map-resolved with the
  Tier-default-alias floor, and the scribe-class literal `sonnet` — plus the
  never-omit sibling-alias host-reject retry. Prose MUST use
  **Model map** and **Tier default** (not “model config” / “hardcoded model”).
  YAML `name` + `description` required. MUST NOT mention `--help` (smoke
  FLAG_RE). MUST document the local writer, `/setup models`, `/adjust-agent`
  `--model` sugar, and `/doctor` `models.map`. MUST document the sibling
  `effort` map, the M23 token allowlist, per-field precedence, empty =
  **inherited effort**, M9 on effort, `set-effort` / `unset-effort`,
  `/setup models` effort form, `/adjust-agent --effort` / `--effort-unset`,
  and doctor effort validation. Prose MUST use **inherited effort** (not
  “default effort” / “Tier default” for the effort omit path).

- **M18 — Local writer (CDT-228).** `skills/model-map/write-model.sh` MUST be a
  subprocess CLI (never `source`). Commands: `list`, `set <agent> <string>`,
  `unset <agent>`. MUST write only `$MROOT/.claude/dev-team/models.local.json`
  (same MROOT as M1). MUST NOT write repo `models.json` or
  `~/.claude/dev-team/models.json`. `list` MUST print the 12 M8 names with the
  winning resolved string (MUST call `resolve-model.sh`; MUST NOT reimplement
  merge) or `Tier default` when empty, plus the local path. `list` is
  read-only (MUST NOT mkdir or write). `set` MUST merge
  `{version:1, agents:{...}}`, create parent dirs, and trim the string. Empty
  after trim or unknown agent (not in M8) → exit 64 + usage. `qa` /
  `council-judge` allowed + M9 warn on stderr. `unset` deletes that key;
  missing key OK (exit 0); unknown agent → 64. Unparseable existing local
  file: refuse to write, warn, exit 1. Extra argv after required args
  ignored. Bad argv → 64 + usage. `jq` required for set/unset (missing →
  warn, exit 1); list MAY still call resolve. Tests:
  `skills/model-map/write-model-test.sh`.
  `set-effort <agent> <token>` / `unset-effort <agent>` MUST write only the
  local `effort` object. `set` / `unset` of model MUST NOT drop `effort` or
  unknown extra top-level keys. `set-effort` / `unset-effort` MUST NOT drop
  `agents`. Invalid or unknown agent, or empty / invalid effort token →
  exit 64 + usage; no write. Missing effort key on unset → exit 0.
  `qa` / `council-judge` effort set: write + M9 warn. `list` MUST print the
  12 M8 names with the winning resolved model (`Tier default` when empty)
  AND the winning resolved effort (`inherited` when empty), plus the local
  path. `list` MUST call `resolve-model.sh` and
  `resolve-model.sh --effort` (MUST NOT reimplement merge).
  `set-concurrency <N>` / `unset-concurrency` MUST write only the local
  top-level `concurrency` integer (M34). `set` / `unset` of model and
  `set-effort` / `unset-effort` MUST NOT drop `concurrency`. `list` MUST
  print the cap (`concurrency: <N>` or `concurrency: unbounded`).

- **M19 — Doctor `models.map` (CDT-228).** `/doctor` MUST register check id
  `models.map`, group `config`. No map files at any of the three M11 paths →
  SKIP. All present files valid JSON + `agents` object + values non-empty
  strings + keys known → PASS. Unparseable / `agents` not object / bad value
  / unknown key / `jq` missing → WARN (never FAIL). `qa` or `council-judge`
  override present → WARN (M9 text). `--fix` MUST NOT rewrite the map (not
  on the allowlist). WARN MUST NOT block `/setup team` (doctor exit 1, not
  2). A present file with only `effort` (no `agents`) is present → validate
  effort (MUST NOT SKIP the file). Effort keys MUST be in the mappable set;
  values MUST be M23 tokens after trim+lowercase. `qa` / `council-judge` in
  either `agents` or `effort` → WARN (M9 text). Unparseable / `effort` not
  an object / bad effort value / unknown effort key → WARN (never FAIL).
  A present `concurrency` key: M35 (WARN-never-FAIL).

- **M20 — `/setup models` (CDT-228).** `/setup` MUST dispatch sub `models`.
  Bare `/setup models` → `write-model.sh list`. `set` / `unset` pass through.
  Unknown `/setup` sub still prints usage and MUST NOT mutate; `models` is a
  known sub. MUST NOT hard-gate on doctor. Usage and routing table MUST list
  `models`. Command markdown MUST call `write-model.sh` via `plugin-dir.sh
  file` (MUST NOT inline JSON writes). `set-effort` / `unset-effort` MUST
  pass through unchanged. Bare list MUST include effort. Usage and routing
  table MUST list the effort form.
  `set-concurrency` / `unset-concurrency` MUST pass through unchanged (M36).
  Bare list MUST include the cap. Usage and routing table MUST list both
  forms.

- **M21 — `/adjust-agent` model sugar (CDT-228).**
  `/adjust-agent <agent> --model <string>` → `write-model.sh set`.
  `/adjust-agent <agent> --model-unset` → `write-model.sh unset`. Parse these
  flags BEFORE treating remainder as a directives prompt. MUST NOT mix into
  Step 6 conversational directives. `council-judge` is mappable (M8) even
  though it is not in the 7-agent dashboard roster.
  `/adjust-agent <agent> --effort <token>` → `write-model.sh set-effort`.
  `/adjust-agent <agent> --effort-unset` → `write-model.sh unset-effort`.
  `--model` and `--effort` MAY appear in one invocation; each writes only
  its field. Dashboard for the 7 behavioral agents MUST add an Effort
  column (`inherited` when empty).

- **M22 — Effort schema (AC1).** Each layer MAY include a sibling top-level
  `"effort": { "<name>": "<token>" }`. Partial `effort` is fine. Absent
  `effort` or `{"effort":{}}` MUST print empty effort stdout and MUST NOT
  warn for effort (together with empty/absent `agents` this is M3
  zero-config). Example legal layer:
  `{ "version": 1, "agents": { "ic4": "haiku" }, "effort": { "ic4": "high", "qa": "max" } }`.

- **M23 — Effort tokens (AC4, AC6).** Closed allowlist after trim and
  lowercase: `low`, `medium`, `high`, `xhigh`, `max`. No aliases. A listed
  `effort.<name>` value MUST be a string that, after trim+lowercase, is in
  that set. The resolver MUST print that lowercase token on stdout with at
  most one trailing newline. Warnings MUST go to stderr only.

- **M24 — Effort CLI (AC6, AC8).** Callers MUST invoke
  `bash skills/model-map/resolve-model.sh --effort <agent>` as a subprocess
  via `plugin-dir.sh file` (never `source`). `--effort` MUST be argv[1]
  (flag-first). Default `resolve-model.sh <agent>` (no `--effort`) stdout,
  stderr, and exit MUST remain byte-identical to the pre-CDT-229 model
  contract. `resolve-model.sh <agent> --effort` is extra argv on the model
  path (M5) and MUST be ignored (model emit, not effort). Spawn sites MUST
  NOT parse a second stdout line from the model call. One PDH lookup MAY be
  reused for both invocations in the same fence. Exit `0` on missing file,
  empty map, bad config, unknown agent name, and ignored internal keys.
  Exit `64` only when the agent argument is missing or empty. Extra argv
  after the agent MUST be ignored. Usage on stderr when the model-path
  agent is missing stays `usage: resolve-model.sh <agent>`. Usage when
  `--effort` is given and the agent is missing:
  `usage: resolve-model.sh --effort <agent>`.

- **M25 — Effort merge / config-bad (AC3, AC5).** Per-field first-hit:
  local → repo → global → omit (**inherited effort**). Independent of the
  model winner. Fixture: local `agents.ic4=haiku` (no effort) + repo
  `agents.ic4=sonnet` + `effort.ic4=high` → model `haiku`, effort `high`.
  Inverse: local `effort.ic4=low` only + repo both → model from repo,
  effort `low`. Unparseable JSON MUST skip the whole layer (model + effort)
  and MUST use the existing M6 path prefix
  (`model-map: unparseable JSON at <path>; using Tier default`). `effort`
  present but not an object: warn
  `model-map: effort is not an object; using inherited effort`, skip
  effort on that layer, still resolve `agents` from that layer if valid. A
  listed effort key with null / non-string / empty-after-trim / not in the
  M23 allowlist after trim+lowercase: warn
  `model-map: effort.<name> is not a valid effort token; using inherited effort`,
  fall through to the next layer (MUST NOT freeze omit while a lower layer
  has a valid token). `jq` absent: empty effort stdout plus the existing
  `model-map: jq not found; using Tier default` warn; MUST NOT read any
  layer. Unknown `effort` keys: M7 warn per layer
  (`model-map: unknown agent key '<name>' ignored`); other keys still
  resolve. Internals argv (`distiller` / `project-init`): always empty
  effort stdout (M8); those keys still M7-warn. An argv name outside M8
  and those two internals: empty effort stdout, exit 0, existing
  unknown-agent prefix. MUST NOT read `DEVTEAM_MODEL_*`. MUST NOT mkdir or
  write (M10). An `--effort` invocation MUST M7-scan `effort` keys only
  (not `agents` keys). A model invocation MUST M7-scan `agents` keys only
  (not `effort` keys).

- **M26 — Effort adversarial (AC7).** A valid effort token for `qa` or
  `council-judge` MUST be emitted. The resolver MUST also warn once on that
  invocation `model-map: override for adversarial role '<name>' is allowed and may weaken the gate`.
  Empty effort stdout for those roles MUST NOT emit M9. M10 read-only still
  holds.

- **M27 — Effort spawn (AC9).** Before every named-roster Agent spawn in
  M13 ∪ M16, the orchestrator MUST run `resolve-model.sh --effort` for that
  agent (fresh shell; SPEC-002 PDH stanza verbatim; `plugin-dir.sh file`;
  last **model** fence line remains `printf '%s\n' "$MODEL"`; the effort
  assignment MUST come after that printf). If stdout is non-empty, pass it
  as the Agent `effort` param. If empty, omit `effort` (MUST NOT pass `""`)
  — this is **inherited effort**. Light Step 8 `@ic4` omit-path MUST still
  pass `effort: low` (SPEC-009). A non-empty map token MUST win over that
  default. Surface resolver stderr. Continue the pipeline. Resolve the
  agent actually spawned. Named fallback `ic5`→`ic4` resolves `ic4`.
  Unnamed / `general-purpose` / Explore MUST omit the effort fence. MUST
  NOT wire the **effort** half into `skills/council/workflow.js`
  (CDT-641; SPEC-042 M8): that file passes `model` only (SPEC-042 M3 — the
  model seam is the wired half, per the M16 site-4 fence and SPEC-013 §
  Council-on-Workflow execution path) and MUST NOT pass `effort` from a
  `workflow.js` `agent()` call (F1: the Agent tool has no `effort` param;
  `opts.effort` untested, out of scope). MUST NOT expand the
  spawn-site set beyond M13 ∪ M16.

- **M28 — Effort host-reject (AC10).** **Superseded — F1.** The host has no
  Agent `effort` param, so this retry path never runs as designed. Keep the
  text for history. Do not implement it on a new surface.
  If Agent spawn fails and the failure
  is attributed to the `effort` param (invalid / unknown / unsupported
  effort), retry **once** omitting `effort` (light Step 8 `@ic4` omit-path
  then uses `effort: low`; all other sites omit) and warn
  `model-map: host rejected effort '<token>' for <agent>; retrying with inherited effort`.
  Model host-reject (M14) stays independent. Ambiguous spawn failure MUST
  NOT be guessed and MUST NOT combinatorial-retry both params. Other spawn
  failures MUST NOT be retried as an effort fallback. MUST NOT probe the
  host for effort validity.

- **M29 — Effort static CI (AC11, AC12).** `skills/model-map/spawn-site-test.sh`
  MUST fail if any M13 ∪ M16 site's committed template/prose lacks
  `resolve-model.sh --effort` or M28 host-reject language (`retry once` and
  `host rejected effort`). Negatives unchanged: `commands/handoff.md` and
  `skills/handoff/` MUST NOT contain `resolve-model.sh` or `--effort` as a
  resolver invocation.
  These `--effort` assertions are retained deliberately. F1 makes the prose
  they guard inert — the Agent tool has no `effort` param — but retiring the
  effort **surface** (resolver flag, `set-effort`, `/adjust-agent --effort`,
  and this prose) is a separate ticket. Until that ticket lands, the
  assertions MUST keep the surface internally consistent rather than half
  removed.
  The frontmatter half of this MUST is **replaced**, not annotated. The
  former requirement — that no `agents/*.md` gain an `effort:` key, and that
  all 10 `model:` lines stay unchanged — is deleted. `spawn-site-test.sh`
  MUST NOT assert the absence of `effort:` frontmatter. It MUST instead
  assert, for all 12 agents, that `model:` and `effort:` are present and
  match the SPEC-003 § Tier table (M12). Rationale: F3 and F6 make
  frontmatter the only substrate that reaches a namespaced roster spawn, so
  the old assertion blocked the one mechanism that works.

- **M30 — Concurrency schema (CDT-573).** Each layer MAY include a top-level
  `"concurrency": <N>` JSON integer, `N` ≥ 1. Partial maps are fine. Absent
  key, JSON `null`, or empty string MUST print empty `--concurrency` stdout
  (unbounded) and MUST NOT warn. MUST NOT store the cap inside `agents`
  values. MUST NOT bump `version` for this key. Pre-CDT-573 readers ignore
  it (M2).

- **M31 — Concurrency CLI.** Callers MUST invoke
  `bash skills/model-map/resolve-model.sh --concurrency` as a subprocess via
  `plugin-dir.sh file` (never `source`). `--concurrency` MUST be argv[1]
  (flag-first). No agent argument. Stdout: the integer, or empty
  (unbounded), with at most one trailing newline. Warnings on stderr only.
  Extra argv after the flag MUST be ignored. Usage when the flag is given
  as a mode with a missing/malformed invocation:
  `usage: resolve-model.sh --concurrency`. Default `resolve-model.sh <agent>`
  (no `--concurrency`) stdout, stderr, and exit MUST remain byte-identical
  to the pre-CDT-573 model contract, including when a layer carries
  `concurrency` (valid or invalid). `resolve-model.sh <agent> --concurrency`
  is extra argv on the model path (M5) and MUST be ignored (model emit, not
  cap emit).

- **M32 — Concurrency merge.** First-hit: local → repo → global → omit
  (unbounded). Independent of the model winner and of effort. Unparseable
  JSON MUST skip the whole layer (existing M6 path prefix) and continue.
  `concurrency` present but not a JSON integer ≥ 1: M33 fail-closed (this
  mode does not fall through). Empty / absent / `null` / `""`: skip that
  layer, continue (unbounded if none remain). `jq` absent: empty stdout plus
  the existing `model-map: jq not found; using Tier default` warn; MUST NOT
  read any layer. MUST NOT read `DEVTEAM_MODEL_*`. MUST NOT mkdir or write
  (M10). Flag and env merge live with the invoker (SPEC-013 Spawn
  concurrency cap): flag > `COUNCIL_CONCURRENCY` > this map result.
  Empty-string env is unset.

- **M33 — Concurrency fail-closed.** An invalid stored map value (non-
  integer, < 1, non-numeric string, boolean, array, object) MUST make
  `resolve-model.sh --concurrency` exit 64 and print a stderr warning.
  Invokers MUST treat 64 as preflight failure and MUST NOT silently run
  unbounded. There is no upper ceiling. Named-roster resolves (M5) MUST
  still exit 0. The merge helper (SPEC-013 Spawn concurrency cap) MUST
  validate `COUNCIL_CONCURRENCY` on every path that reaches it, including
  when `--flag` wins: a set, non-empty, non-cap env value exits 64 with a
  stderr warning that names the variable (CDT-574-C3). An empty-string env
  is unset. This mode stays lazy: the merge helper reads the map only when
  the flag and the env are both unset, so a flag run never reaches it.

- **M34 — Concurrency writer.** `write-model.sh set-concurrency <N>` /
  `unset-concurrency` MUST write only
  `$MROOT/.claude/dev-team/models.local.json`. `N` after trim MUST be an
  integer ≥ 1; else exit 64 + usage, no write. `unset-concurrency` with no
  key → exit 0. `set` / `unset` / `set-effort` / `unset-effort` MUST NOT
  drop `concurrency`. `set-concurrency` MUST NOT drop `agents` or `effort`.
  Unparseable existing local: refuse, warn, exit 1. `list` MUST print
  `concurrency: <N>` or `concurrency: unbounded` by calling
  `resolve-model.sh --concurrency` (MUST NOT reimplement merge).

- **M35 — Doctor `concurrency` (CDT-573).** `/doctor` check `models.map`
  MUST validate a present `concurrency` key: JSON integer ≥ 1 is fine; any
  other type or value < 1 → WARN (never FAIL). Absent key → no concurrency
  finding (MUST NOT SKIP the file solely because `concurrency` is absent).
  WARN MUST NOT block `/setup team` (doctor exit 1, not 2). `--fix` MUST
  NOT rewrite the map. No SPEC-022 file churn beyond this check.

- **M36 — `/setup models` concurrency.** `/setup models set-concurrency <N>`
  / `unset-concurrency` MUST pass through to `write-model.sh`. Bare list
  MUST include the cap. Usage and routing table MUST list both forms.

- **M37 — Slug validation (CDT-603).** `skills/model-map/slug-grammar.sh`
  MUST be a subprocess CLI (never `source`). `--check <slug>` exits 0
  (well-formed, prefix known — a bare slug is always known), 2
  (well-formed, prefix not in the roster; warn class), 1 (malformed;
  reject class), 64 + usage on bad argv. `--roster` prints the known
  prefixes, one per line. The script MUST NOT write files. Grammar: 1–120
  characters of `[A-Za-z0-9._:+~-]` segments, at most two segments joined
  by one `/`; no leading, trailing, or doubled slash. The roster is the
  built-in prefix list plus `$MROOT/.claude/dev-team/model-prefixes.local.json`
  (`{"prefixes": [<string>, …]}`; non-string and empty entries are skipped;
  an unparseable file ignores the extension and warns on stderr; the roster
  keeps working). `write-model.sh set`: class 1 → refuse, exit 64, no
  write; class 2 → warn on stderr and write (the roster is a baseline; the
  host is the spawn gate). `write-model.sh list` stays read-only, MUST
  warn per mapped class-2 slug, and MUST print a `known prefixes:` footer.
  The extension file joins the runtime `.gitignore` fence list.
  `/setup models` pass-through is unchanged.

## MUST NOT

- MUST NOT absorb or alter `HANDOFF_MINER_MODEL` / CDT-203 miner aliases.
- MUST NOT absorb SPEC-019 opencode model selection or `install.sh --assign-models`.
- MUST NOT override distiller internals (`distill_model` / `agents/distiller.md`).
- MUST NOT add tools to `council-judge`.
- MUST NOT write repo or global Model map files from `write-model.sh`.
- MUST NOT overlay or rewrite `agents/*.md` from the Model map (Option B) — a mapped model is a spawn-time param, never a frontmatter write.
- MUST NOT read `DEVTEAM_MODEL_*`.
- MUST NOT FAIL `/doctor` `models.map` (WARN or SKIP only).
- MUST NOT pass `""` as the Agent `effort` param. **Superseded — F1.**
- MUST NOT assert the absence of `effort:` frontmatter in `agents/*.md`, and MUST NOT treat the sibling `effort` map as the SoT for any agent's effort. Frontmatter is the only substrate that reaches a namespaced roster spawn (F3, F6); SPEC-003 § Tier table is the SoT.
- MUST NOT wire the effort half into `skills/council/workflow.js` (M27; SPEC-042 M8). CDT-641 wires the **model** half there (SPEC-042 M3); the file MUST NOT pass `effort` (F1).
- MUST NOT parse a second stdout line from `resolve-model.sh <agent>`.
- MUST NOT store effort inside `agents` values or bump the layer `version`.

## SHOULD

- SHOULD keep resolver under 200 lines and `test.sh` under 400 lines.
- SHOULD treat a lone newline on empty stdout as equivalent to zero bytes
  (`$(...)` strips one trailing newline).
- SHOULD add effort bite-tests in `skills/model-map/effort-test.sh` when
  `test.sh` or `write-model-test.sh` would exceed 400 lines.

## Test

- File absent and empty `agents` object → empty stdout, no stderr, exit 0 (M3)
- Valid `agents.pm` string → trimmed stdout, exit 0 (M4)
- Partial map: listed agent emits; omitted agent empty (M4)
- Unparseable JSON, non-object `agents`, null/non-string/empty value, `jq`
      missing from PATH → empty stdout, matching M6 prefix, exit 0 (M6)
- Unknown key (typo) warns M7 and does not block other keys (M7)
- `distiller` / `project-init` argv always empty; key present still M7-warns (M8)
- `qa` valid string emits and prints M9 adversarial warning (M9)
- Local beats repo beats global for the same agent (M11)
- Partial maps compose across layers (M11)
- Bad local value (null/empty) + good repo → repo string + M6 warn (M11)
- Unparseable local + good repo → repo string + unparseable warn (M11)
- Absent local, present repo → repo (M11)
- All layers absent → empty, no warn (M3)
- Local + repo `models.json` at MROOT → local wins; `DEVTEAM_MODEL_pm`
      ignored (M11)
- Worktree/subdir `.claude/dev-team/models.local.json` ignored when
      git-common-dir MROOT has a different file (M1)
- Missing argv → exit 64 + usage line (M5)
- Resolver does not create the file or parent dirs (M10)
- Stdout/stderr split: model never on stderr; warnings never on stdout (M4)
- `spawn-site-test.sh` greps `resolve-model.sh` at every M13 ∪ M16 site (M15)
- `spawn-site-test.sh` greps host-reject retry prose at those sites (M14)
- Positive M16 sites: `skills/kickoff/SKILL.md`, `skills/epic/SKILL.md`,
      `skills/debug/SKILL.md`, `skills/fix-ticket/SKILL.md`,
      `skills/council/SKILL.md`, `skills/council/SKILL.md`,
      `skills/bug-hunt/SKILL.md` contain `resolve-model.sh` (M16)
- Negative: `skills/handoff/SKILL.md` and `skills/handoff/` have no
      `resolve-model.sh` (M16)
- All 12 `agents/*.md` `model:` AND `effort:` lines match the SPEC-003 § Tier table (M12)
- `finder` / `debugger` resolve a mapped model and never gain `Write` / `Edit` (M12)
- `bash skills/spec-tooling/check-format.sh specs/core/SPEC-037-per-agent-model-map.md` exits 0
- `slug-grammar.sh --check` exit classes 0/2/1/64; bare slugs known; extension admits, unparseable warns and does not admit; `--roster` prints built-ins + extension (M37)
- `write-model.sh set` refuses malformed slugs (64, no write) and writes unrostered prefixes with a warn; `list` warns mapped unrostered slugs + prints the `known prefixes:` footer, read-only on the no-jq PATH (M37)
- `write-model.sh set` writes only local `models.local.json`; repo/global unchanged (M18)
- `write-model.sh list` prints 12 M8 names + local path; empty resolve → `Tier default` (M18)
- `write-model.sh list` calls `resolve-model.sh` (repo string wins when local omits) (M18)
- Unknown agent / empty string / bad argv → exit 64 + usage; extra argv ignored (M18)
- Unparseable existing local → set/unset refuse, exit 1, file unchanged (M18)
- `qa` / `council-judge` set emits M9 warn and writes (M18)
- `/setup` usage lists `models`; unknown sub still MUST NOT mutate (M20)
- `/adjust-agent` documents `--model` / `--model-unset` before Step 6 (M21)
- `/doctor --only models.map`: no files SKIP; valid PASS; unparseable/unknown/bad/jq-missing/M9 WARN; never FAIL (M19)
- `/doctor --fix` does not rewrite the map (M19)
- `spawn-site-test.sh` still forbids production `.sh` redirect onto `models.local.json` except `write-model.sh` (M18)
- Absent `effort` / empty `effort` object → empty `--effort` stdout, no warn (M22)
- Valid `effort.ic4=high` → stdout `high`, exit 0 (M23)
- `effort.ic4= HIGH ` → stdout `high` (trim+lowercase) (M23)
- Bad effort value (null / non-string / empty / not in allowlist) → M25 prefix, fall through (M25)
- `effort` not an object → skip effort on that layer, still resolve `agents` (M25)
- Unparseable JSON on `--effort` → whole-layer skip, existing M6 path prefix (M25)
- Per-field first-hit fixture: local model + repo effort compose; inverse (M25)
- Unknown `effort` key M7-warns; other effort keys still resolve (M25)
- `distiller` / `project-init` `--effort` always empty (M25)
- `qa` valid effort emits + M9; empty effort for `qa` does not M9 (M26)
- Default `resolve-model.sh <agent>` still matches pre-CDT-229 model contract (M24)
- `resolve-model.sh <agent> --effort` ignores the flag (model emit) (M24)
- `--effort` missing agent → exit 64 + `usage: resolve-model.sh --effort <agent>` (M24)
- `write-model.sh set-effort` writes only local `effort`; does not drop `agents` (M18)
- `write-model.sh set` does not drop `effort` (M18)
- Invalid effort token / unknown agent on set-effort → 64, no write (M18)
- `list` prints model (`Tier default`) and effort (`inherited`) via resolver (M18)
- `/doctor --only models.map`: effort-only file is present (not SKIP); bad token WARN; never FAIL (M19)
- `spawn-site-test.sh` greps `resolve-model.sh --effort` and `host rejected effort` at every M13 ∪ M16 site (M29)
- `spawn-site-test.sh` asserts `effort:` frontmatter is PRESENT and Tier-table-matching on all 12 agents, and carries no assertion that it is absent (M12 / M29)
- `resolve-model.sh finder` / `resolve-model.sh debugger` emit a mapped string and are not unknown-agent (M8)
- `write-model.sh list` prints 12 mappable names including `finder`, `debugger`, `advisor`, and `council-scribe` (M8 / M18)
- `/doctor --only models.map` accepts `finder` / `debugger` keys without an unknown-key WARN (M8 / M19)
- All three M8 enforcement points (`resolve-model.sh`, `write-model.sh`, `doctor.sh`) carry the identical mappable set (M8)
- Absent `concurrency` / empty / `null` / `""` → empty `--concurrency` stdout, no warn, exit 0 (M30)
- Valid `concurrency: 4` → stdout `4`, exit 0 (M31)
- Invalid stored cap (0, -1, `"2"`, `true`, `{}`) → exit 64 + stderr (M33)
- Named-roster `resolve-model.sh ic4` still exit 0 + model emit when the stored cap is invalid (M5 / M31)
- Local beats repo beats global for `concurrency` (M32)
- `write-model.sh set-concurrency 4` writes only local; does not drop `agents` / `effort` (M34)
- `write-model.sh set` does not drop `concurrency` (M34)
- Invalid `set-concurrency` argv → 64, no write (M34)
- `list` prints `concurrency: <N>` or `concurrency: unbounded` via `resolve-model.sh --concurrency` (M34)
- `/setup models` usage lists `set-concurrency` / `unset-concurrency` (M36)
- `/doctor --only models.map`: bad `concurrency` WARN, never FAIL; absent key does not SKIP the file (M35)
- Forward-compat fixture: a layer with `concurrency` still resolves `agents` (M2)

## Validation

- Spec reviewed against CDT-222 + CDT-226 + CDT-227 + CDT-228 ACs
- Spec reviewed against CDT-229 ACs (effort sibling map)
- Bite-tests green without a live LLM
- `/orchestrate` and remaining named-roster spawn templates call the resolver
- Status promoted DRAFT → ACTIVE (WP 5-06, CDT-304). The map and the effort writer are shipped.
- Spec reviewed against CDT-573 ACs (top-level `concurrency`, `--concurrency`,
  `set-concurrency` / `unset-concurrency`, doctor WARN, named-roster isolation)

## Acceptance criteria

Format and rules: SPEC-033 M14(g) and M14(h).

### CDT-573

- **AC4.** Resolution: flag > COUNCIL_CONCURRENCY > Model map local > repo > global. Absent everywhere = unbounded. Empty map value = unbounded. Empty-string env = unset (not invalid).
  Verify: bash skills/model-map/concurrency-test.sh
- **AC6.** Model map: top-level integer `concurrency`; `write-model.sh set-concurrency` / `unset-concurrency` write the LOCAL layer only; `/setup models` grammar grows both; `list` shows the cap; a layer with the new key still resolves `agents` (forward-compat; extra top-level keys ignored).
  Verify: bash skills/model-map/write-model-test.sh
- **AC12.** `/doctor` check `models.map` validates the `concurrency` key and is WARN-never-FAIL (never FAIL, never silent skip of a present bad value).
  Verify: bash skills/doctor/test.sh

### CDT-603

- **AC1.** Write-time validation: `write-model.sh set <agent> <slug>` refuses a malformed slug (whitespace, shell metacharacters, leading/trailing/doubled slash, three segments, >120 chars, empty) with exit 64 and no write; a well-formed slug with an unrostered prefix writes with a stderr warn naming the prefix.
  Verify: bash skills/model-map/write-model-test.sh
- **AC2.** One seam: `slug-grammar.sh --check <slug>` exit classes 0 = known (bare slugs always), 2 = unrostered prefix (warn class), 1 = malformed (reject class), 64 = argv; `--roster` prints built-ins plus the local extension `$MROOT/.claude/dev-team/model-prefixes.local.json`; non-string entries skip; an unparseable extension warns and does not admit.
  Verify: bash skills/model-map/slug-grammar-test.sh
- **AC3.** Display: `write-model.sh list` warns for every mapped slug whose prefix is unrostered and prints the `known prefixes:` footer, so `/setup models` surfaces a pickable list; `list` stays read-only and survives the no-jq PATH.
  Verify: bash skills/model-map/write-model-test.sh

### CDT-654

- **A.** The name. `council-scribe` is mappable: `mappable-names.sh --is council-scribe` exits 0, `--list` carries 12 names ending `council-scribe`, and `--internal-empty` stays exactly `distiller` and `project-init`. `resolve-model.sh`, `write-model.sh`, and the `/doctor` `models.map` check keep delegating the set to the helper — no literal `council-scribe` appears in `resolve-model.sh`.
  Verify: bash skills/model-map/test.sh
- **B.** The fence. The three Workflow-path scribe sites (Extract, Cross-review, Phase 4) in `skills/council/workflow.js` pass `model: mapModel('council-scribe')` — the same per-run resolve cache and floor semantics as `finder` and `council-judge`; the single-site `SCRIBE_MODEL_PIN` constant is absent from the file; no `effort` reaches the Workflow path (SPEC-037 F1).
  Verify: bash skills/council/test-workflow-static.sh
- **C.** The P2 floor survives. With no scribe key in any map layer, every scribe-class spawn resolves `sonnet` (the SPEC-042 M2 P2 policy value, deliberately below the opus/high Tier row) and a model-attributed reject degrades without a sibling retry; a mapped `council-scribe` key wins at every scribe site. The P1 alias tables carry no scribe row.
  Verify: bash skills/council/test-workflow-f21.sh
- **D.** The Task path keeps its P2 literal pins — the spawn-site scanner exempts `council-scribe` P2 literals from the mappable-role flag, and the M6 mappability bite probes a non-mappable sentinel instead of the now-mappable name.
  Verify: bash skills/model-map/spawn-site-test.sh
- **E.** Dashboards name it: `/adjust-agent` prose lists `council-scribe` as mappable-internal and `write-model.sh list` prints 12 names.
  Verify: bash skills/model-map/write-model-test.sh
- **F.** Spec coherence: SPEC-037 M8/M16/M18 and the M8 test lines state 12 names; SPEC-042's M8 boundary, MUST-NOT fences and Test bullets describe the fence swap and the floor survival; SPEC-013 § Workflow execution path names `council-scribe` among the mappable Workflow roles with the P2 floor; SPEC-039's 11-name freeze carries the CDT-654 amendment note; docs count 12.
  Verify: bash skills/docs-drift/test.sh
- **G.** [process] The touched suites pass on the changed tree: `bash skills/model-map/test.sh`, `bash skills/model-map/spawn-site-test.sh`, `bash skills/model-map/write-model-test.sh`, `bash skills/model-map/effort-test.sh`, `bash skills/model-map/effort-write-test.sh`, `bash skills/model-map/concurrency-test.sh`, `bash skills/council/test-workflow-static.sh`, `bash skills/council/test-workflow-f21.sh` each exit 0.

### CDT-711

- **AC1.** `skills/model-map/SKILL.md` carries an omp host-adaptation section that routes fence output on omp: non-empty model stdout → `omp config set task.agentModelOverrides` with the record `{agent: <string>}` **merged** into the existing record (merge, never clobber); empty stdout → no key write (session default stands). Effort routes post-spawn via `write agent://<id>/effort` (effort tokens accepted, snap to supported levels; no per-agent effort config key exists — global `defaultThinkingLevel` only). The section states the seam facts as probe-verified (orchestrator probe 2026-11-30, omp 19.3.0): preset aliases (`opus`/`sonnet`/`fable` and the Tier-default aliases) are accepted as record values and resolve through the host's `modelPresets`; the spawn call carries no `model`/`effort` param; `write agent://<id>/model` takes a task agent kind, not a model string. It gives the SPEC-042 M4 sibling-alias retry an omp story: on a model-attributed failure, merge the sibling alias into the record, respawn once, warn with the canonical M4 string; MUST NOT omit on that retry.
  Verify: bash skills/model-map/test.sh
- **AC2.** Shared routing note, not 8 pasted copies: `skills/orchestrate/steps/spawn-pm-tl-finder.md` carries the host-conditional routing pointer next to the "Model-map fences stay in the caller" line, and every covered-site step file that spawns named roles on omp (`skills/orchestrate/steps/04-kickoff.md`, `06-design.md`, `08-execute.md`, `09-review.md`, `10-qa.md`, `skills/kickoff/SKILL.md`, `skills/epic/mode-a-decompose.md`) carries the one-line pointer naming the SKILL.md omp section. The full note text lives once (the SKILL.md omp section, referenced from the canonical fence `skills/model-map/spawn-fence.md`); no step file pastes it.
  Verify: bash skills/model-map/spawn-site-test.sh
- **AC3.** `docs/internal/omp-host.md` records the resolved fact set (evidence: orchestrator probe 2026-11-30, omp 19.3.0), phrased as the probe verified it: on omp 19.3.0 the advertised task-spawn `tasks[]` schema carries no `model` property (per-call `model` exists in the wire shape only when the operator-gated `task.perCallModel` is on, default off; ungated per-task keys `name`/`agent`/`solutionSpace`/`task`); omp ignores agent frontmatter `model:` for subagents and `resolvedModel` lands on `modelRoles.default`; `write agent://<id>/model` takes a task agent kind, not a model string; the model seam is the config record `task.agentModelOverrides`, user-GLOBAL layer only (`~/.omp/agent/config.yml`; `omp config set` has no project scope for it — `--scope` applies to `config list` only) with restore verb `omp config set task.agentModelOverrides '{}'` for the no-prior-record case; effort has only the post-spawn `write agent://<id>/effort` seam (the task-spawn `effort` wire property requires `task.enableEffort=true`, default off); the agent-harness bash registers `resolve` as a special builtin that shadows `skills/plugin-dir.sh`'s internal `resolve()`, so omp-side fences invoke `/bin/bash skills/plugin-dir.sh ...`.
  Verify: bash skills/model-map/test.sh
- **AC4.** [process] Dogfood test run on omp (manual, orchestrator-owned; the release's evidence record — not a scripted suite): with a `pm` map key resolving a fence string, applying the seam and spawning `pm` via `task` yields a child whose `session_init`/task-result model is the map-resolved model — not `modelRoles.default`; a post-spawn `write agent://<id>/effort high` lands on the live child. The record is restored after the test run per AC6's snapshot rule (`{}` only when no record pre-existed) and the evidence is posted to CDT-711.
- **AC5.** `skills/model-map/test.sh` gains a static check (grep of committed docs, no host calls): the SKILL.md omp host-adaptation section exists and names `task.agentModelOverrides` and `agent://<id>/effort`; `docs/internal/omp-host.md` records the facts pair — task schema has no `model` param, frontmatter `model:` ignored for subagents.
  Verify: bash skills/model-map/test.sh
- **AC6.** Global-scope hygiene in the omp section: snapshot the existing `task.agentModelOverrides` record before the first write (preflight), merge every write into it, and restore the snapshot at run end (documented restore step). The section names the side effect verbatim: the write is user-global and affects every omp project's spawns for those agents.
  Verify: bash skills/model-map/test.sh

## Version History

| Date | Change |
|------|--------|
| 2026-11-30 | CDT-708 T13 (spec amendments): Covers keys re-keyed; `--concurrency` consumer cites merged (CDT-708). |
| 2026-11-29 | CDT-603 — **M37** added: the model-slug grammar + prefix roster seam (`skills/model-map/slug-grammar.sh`). `write-model.sh set` refuses malformed slugs (64, no write) and writes unrostered prefixes with a warn; `list` warns on mapped unrostered slugs and prints the `known prefixes:` footer; the runtime `.gitignore` fence gains the extension-file entry. Status stays ACTIVE. |
| 2026-11-24 | CDT-654 — **M8** gains `council-scribe` (12 names). The **M16 site 4** note is amended: the mappable-set exclusion ends — the Workflow-path scribe sites resolve through the map fence, and the P2 `sonnet` (maintainer ruling 2026-11-18) survives as the fence floor and the Task-path P2 literal; the plugin ships no scribe map key. **M18** and the M8 test lines state 12 names. Status stays ACTIVE. |
| 2026-11-18 | CDT-641 (SPEC-042): the Model map stops treating council spawns as omit sites. **M14** gains a scope clause — the omit retry stays for the M13 ∪ M16 sites outside the council/workflow covered set, and a covered site takes SPEC-042 M4's sibling-alias retry (never omit, alias fixed at pin time). **M16 site 4** is rewritten: the `/council` fence covers the whole tribunal (Phase 1 extractor, Phase 2 named fallback chain, Phase 2.5, Phase 3, Phase 4, Phase 5 incl. the bundle-cap parts, `--blind` wave + quorum analyst), so the former "MUST NOT wire Phase 1 / Phase 3 / Phase 4 / `--blind`" is inverted; at those sites empty map stdout passes the SPEC-003 § Tier-default alias, a tool-less `council-scribe`-class role pins the literal `sonnet`, and `council-scribe` stays outside the M8 mappable set (CDT-654 owns that join). **M17**'s omit list is scoped to non-council sites and the skill doc gains the two pin classes. **M27** and the MUST NOT line are amended: `skills/council/workflow.js` carries `model` (SPEC-042 M3) and stays `effort`-free (F1). Status stays ACTIVE. |
| 2026-10-22 | CDT-574-C3 — M33 gains the env-validation clause for `resolve-concurrency.sh`: `COUNCIL_CONCURRENCY` is validated on every path that reaches it, including when `--flag` wins (exit 64 + a stderr warning naming the variable). An empty-string env is unset. The map layer stays lazy: the merge helper reads it only when the flag and env are both unset, so the M30–M32 map contract and the flag > env > map precedence for valid values are unchanged. Status stays ACTIVE. |
| 2026-10-22 | CDT-574-C5 — M18 and the M8 test lines state 11 names, matching M8 (`advisor` joins under SPEC-039 M36) and `mappable-names.sh --list`. `/setup models` docs list `advisor`. The model-map list bite-tests loop over `mappable-names.sh --list` (count-blind). Historical rows keep their facts; only the stale count literal is dropped from them. Status stays ACTIVE. |
| 2026-10-21 | CDT-573: top-level integer `concurrency` (M30–M36); `resolve-model.sh --concurrency` isolated from named-roster (fail-closed 64 never aborts `resolve-model.sh <agent>`); `set-concurrency` / `unset-concurrency` local-only; `/setup models` grammar; doctor `models.map` WARN-never-FAIL on the key; forward-compat extra-key ignore (M2). Status stays ACTIVE. |
| 2026-10-01 | WP 5-06 (CDT-304, CDT-326): Status DRAFT → ACTIVE. M18 restates the M8 name count to match `write-model.sh list`. The effort CLI stays. It is not a no-op (`resolve-model.sh --effort`, `effort-write-test.sh`). |

| 2026-09-08 | CDT-243 — M16 site 1 adds Step 2 `@finder` (Codebase Explorer); MUST NOT fence applies only to Step 4b verifier. M17 omit list drops explorer. Status stays DRAFT. |
| 2026-08-30 | F7, F8 (CDT-230 kickoff Step 4b). F7: omitted `effort:` inherits `settings.json` `effortLevel`, the project-wide depth lever left available under F6. F8: `model:` and `effort:` compose in one frontmatter file — the combination every roster agent ships under Option A. Both verified with the same forwarding-listener method as F1–F6. |
| 2026-08-30 | CDT-230 — M8 widened the mappable set (`finder`, `debugger` added) and now names all three duplicated enforcement points as one contract. M12 **replaced**: `effort:` frontmatter is REQUIRED on all 12 agents and must match the SPEC-003 § Tier table (was: prohibited); SPEC-003 stays SoT for both columns; `finder`/`debugger` tool floor added. M29 **replaced**: the frontmatter-absence assertion is deleted and inverted to a presence + Tier-table assertion; the `--effort` spawn-site assertions are deliberately RETAINED, since retiring the effort surface is a separate ticket. MUST NOT list: the struck effort-frontmatter line replaced with a positive prohibition on asserting its absence. M16 sites 3–5 re-pointed to `debugger` (premise) and `finder` (council Phase 2 / 2.5, bug-hunt S1 / S2), with an `ic5` host-reject fallback. Status stays DRAFT. |
| 2026-08-30 | Host capability findings F1–F6 (Claude Code 2.1.236). The Agent tool has no `effort` param, so M22–M29 never took effect. Frontmatter `effort:` works for subagents and is the only substrate that reaches a namespaced roster spawn. Option A recorded. M12 / M29 / MUST NOT effort-frontmatter prohibition marked void. Model half unaffected. Status stays DRAFT. |
| 2026-08-27 | CDT-229 — sibling `effort` map (M22–M29); `resolve-model.sh --effort`; per-field first-hit; inherited effort omit path; light Step 8 `@ic4` omit-path `low` (SPEC-009). Status stays DRAFT. |
| 2026-08-26 | CDT-228 — retitle Per-agent Model map; M18 local writer; M19 doctor `models.map` WARN-never-FAIL; M20 `/setup models`; M21 `/adjust-agent --model` sugar. Status stays DRAFT. |
| 2026-08-26 | CDT-227 — M11 three-layer merge (local → repo → global); bad-value fallthrough; DEVTEAM_MODEL_* still ignored |
| 2026-08-26 | CDT-226 — M16 remaining named-roster spawn surfaces; M15 covers M13 ∪ M16; M17 not orchestrate-only |
| 2026-08-26 | Initial DRAFT — CDT-222 phase 1 local Model map + resolver + `/orchestrate` wiring |
## Cross-references

- SPEC-003 — Tier default roster; shipped `model:` frontmatter
- SPEC-002 — `plugin-dir.sh` subprocess; PDH stanza; no-build
- SPEC-018 M3e — host-reject → omit `model` precedent (do not absorb miner aliases)
- SPEC-019 — opencode model selection; out of scope
- SPEC-013 — `council-judge` tool-less contract; Spawn concurrency cap (CDT-573) uses top-level `concurrency`
- SPEC-042 — Council model-pin fence; the covered council/workflow sites (M14 scope, M16 site 4, M17, M27) and the Tier-default-alias floor
- SPEC-007 — distiller `haiku` / `distill_model`; out of scope
- SPEC-005 — `/setup models` dispatch
- SPEC-022 — `/doctor` `models.map` (WARN-never-FAIL)
- SPEC-001 — `/adjust-agent` directives; `--model` is not a directives conversation
- SPEC-021 — skill-bash lint (standalone `.sh` is outside fence scan)
- SPEC-030 — smoke picks up `test.sh` / `*-test.sh`
- SPEC-009 — light Step 8 `@ic4` omit-path default `effort: low`; non-empty map token wins
