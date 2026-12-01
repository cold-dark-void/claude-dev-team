---
name: doctor
description: >
  Diagnose dev-team plugin + project install/config health (PASS/WARN/FAIL
  table) (SPEC-022). Read-only by default; --fix for allowlisted repairs only
  (namespaced dev-team:doctor).
argument-hint: "[--json] [--fix] [--force] [--only <id|group>] [--gate=<orchestration|team>]"
---

# doctor

Deterministic, offline install/config health battery. Diagnoses version pair,
memory stack, hooks, settings, optional deps, worktree locks, plugin
resolution, and opted-in transcript mirror lag. Never bootstraps (that is
`/setup team` / `/setup orchestration`).

## Arguments

Arguments arrive as the text trailing the invocation; treat everything after the
command name as the user's arguments. Flags may combine: `--json --only memory`.
Focused transcript lag: `--only transcript` or `--only transcript.mirror_lag`.

Governing spec: `specs/core/SPEC-022-doctor-install-diagnostics.md`.

## Components

```
skills/doctor/
├── SKILL.md      (this file)
├── doctor.sh     CLI — flags, check registry, render, --fix
└── test.sh       bite-tests (fixtures are built under $TMPDIR)
```

## Interface — doctor.sh

```
doctor.sh [--json] [--fix] [--force] [--only <check-id|group>] [--gate=<orchestration|team>] [-h|--help]
```

| Flag | Effect |
|------|--------|
| (default) | Human table on stdout; read-only |
| `--json` | Single JSON document on stdout; diagnostics on stderr |
| `--fix` | Apply allowlisted repairs only (see below) |
| `--force` | With `--fix`, clear a fresh `distilling_lock` |
| `--only <id\|group>` | Run a subset of checks |
| `--gate=<orchestration\|team>` | Gate-mode self-remediation (M6c / CDT-67) |

### Exit codes

| Code | Meaning (bare / no `--gate`) |
|------|---------|
| 0 | All executed checks PASS |
| 1 | ≥1 WARN, 0 FAIL |
| 2 | ≥1 FAIL |
| 64 | Usage error (unknown flag / bad `--only` / bad `--gate`) |

| Code | Meaning under `--gate=` |
|------|---------|
| 0 | All PASS |
| 1 | ≥1 WARN **or** ≥1 self-remediating FAIL (exact fixit match), 0 blocking FAIL |
| 2 | ≥1 non-self-remediating (blocking) FAIL |

SKIP does not affect the exit code.

**Caller gate (SPEC-022 M6b/M6c):** `/setup team` and `/setup orchestration` MUST
invoke with `--gate=team` / `--gate=orchestration`. Exit ≤1 proceeds; exit 2
blocks. Self-remediating FAILs: status stays **FAIL**, detail annotated
`[self-remediating under --gate=…]`, exact trim(fixit) == `/setup <gate>` only
(no substring). Bare doctor stays strict (any FAIL → 2). Doctor itself stays
non-bootstrap — gating is the caller's job.

### JSON schema (`doctor_schema: "1"`)

```
{
  "doctor_schema": "1",
  "plugin_version": "<semver>",
  "resolved_tier": "dev|cache|marketplace|fallback",
  "gate": "orchestration|team",          // only when --gate set
  "checks": [
    {"id":"…","group":"…","status":"PASS|WARN|FAIL|SKIP","detail":"…",
     "fixit":null|"…","gate_waived":true|false}  // gate_waived only under --gate
  ],
  "summary": {"pass":N,"warn":N,"fail":N,"skip":N
              ,"fail_waived":N,"fail_blocking":N}  // waived/blocking only under --gate
}
```

`fixit` is null on PASS/SKIP. Schema evolves additively only.

## Step 1: Resolve doctor.sh

Install-aware resolution via `plugin-dir.sh` (script ships in the plugin, not
necessarily the project tree):

```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
DOCTOR_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/doctor/doctor.sh)

if [ -z "$DOCTOR_SH" ] || [ ! -f "$DOCTOR_SH" ]; then
  echo "error: skills/doctor/doctor.sh not found in the installed plugin" >&2
  exit 1
fi
```

## Step 2: Invoke doctor (pass-through flags)

Forward any user-supplied flags unchanged. Do not re-parse or re-aggregate:

```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
DOCTOR_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/doctor/doctor.sh)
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
bash "$DOCTOR_SH" "$@"
```

## Step 3: Present output

Print the script's stdout as-is (human table or JSON). Do not reformat.

## Check ids

| id | group |
|----|-------|
| `version.triplet` | version |
| `matrix.cc_version` | version |
| `memory.sqlite3` | memory |
| `memory.db` | memory |
| `memory.schema` | memory |
| `memory.ext.vec` | memory |
| `memory.ext.lembed` | memory |
| `memory.embedding_config` | memory |
| `memory.embed_errors` | memory |
| `memory.advisor` | memory |
| `hooks.events` | hooks |
| `hooks.hygiene` | hooks |
| `hooks.templates` | hooks (dev-checkout only; template hygiene, not dual-copy; SKIP in consumer) |
| `settings.json` | settings |
| `settings.agent_teams` | settings |
| `settings.sandbox_coherence` | settings |
| `settings.sandbox_runtime` | settings |
| `settings.mcp_allow` | settings |
| `deps.jq` | deps |
| `deps.python3` | deps |
| `deps.gh` | deps |
| `worktree.locks` | worktree |
| `worktree.distill_lock` | worktree |
| `plugin.resolve` | plugin |
| `transcript.mirror_lag` | transcript |
| `models.map` | config |
| `handoff.tmp` | handoff |
| `intercom.deps` | intercom |
| `intercom.token` | intercom |
| `intercom.config` | intercom |
| `intercom.offset` | intercom |
| `intercom.heartbeat` | intercom |
| `intercom.lock` | intercom |
| `intercom.daemon` | intercom |
| `intercom.away` | intercom |
| `intercom.topics` | intercom |
| `intercom.spool` | intercom |
| `intercom.poller_stale` | intercom |
| `intercom.slack` | intercom |
| `omp.enabled_providers` | omp |
| `omp.marketplace` | omp |
| `controlplane.units` | controlplane (CDT-658; read-only; WARN-never-FAIL — the service is opt-in; never on `--fix`) |

omp checks (CDT-551) are print-only — doctor never writes omp config or host
state. Paths are injectable for tests: `OMP_CONFIG_FILE`,
`OMP_MARKETPLACE_DIR`, `OMP_CACHE_DIR`; `OMP_BIN=none` simulates an omp-less
host and `OMP_BIN=present` a deterministic omp host (both used by tests).

`memory.advisor` (SPEC-039 M33) reports advisor memory status: present, empty,
or n/a. It never FAILs — empty advisor memory is a normal state. Memory
tooling writes advisor rows only through `require-agent.sh --memory`.

## Severity

| Severity | When |
|----------|------|
| **FAIL** | Triplet drift; unparseable plugin/settings JSON; `schema_version` mismatch; wired hook → missing script; missing canonical hook **event** when `settings.hooks` exists |
| **WARN** | Optional dep absent; uninitialized memory; extension unloadable; embedding config incoherent; embed errors logged in `.claude/memory/.errors.log` (`memory.embed_errors`, CDT-262; never FAIL); un-anchored **managed** hook path / managed pipe / managed script that is not executable (hooks run via `bash`; user-owned hooks silent — CDT-77); stale wt-lock; held distilling_lock; sandbox/`defaultMode` coherence (`bypassPermissions`, `dontAsk`, or `auto` without sandbox); `sandbox.enabled=true` but bwrap runtime init fails (`settings.sandbox_runtime`, CDT-78); Claude Code version drift vs last matrix-probed (`matrix.cc_version`, CDT-59); opted-in cwd transcript `missing`/`lag` (`transcript.mirror_lag`, CDT-221; never FAIL); Model map unparseable / bad value / unknown key / `jq` missing / `qa` or `council-judge` override (`models.map`, CDT-228; never FAIL); Model map `concurrency` that is not a JSON integer ≥ 1 (`models.map`, CDT-573 / SPEC-037 M35; an absent key is not a finding — the file is never skipped for it; never FAIL); intercom daemon down or heartbeat stale (`intercom.daemon` / `intercom.heartbeat`, CDT-509; never FAIL); away on with a FRESH `.wt-lock` / non-numeric `state/away` / bad `topics.json` / missing or unwritable `spool/` / stale `/plugin` poller / missing `/setup slack` stub (`intercom.away` / `intercom.topics` / `intercom.spool` / `intercom.poller_stale` / `intercom.slack`, CDT-532; never FAIL); omp present but `enabledProviders` without `claude-plugins`, or omp config file absent (`omp.enabled_providers`, CDT-551; never FAIL); stale omp marketplace copy older than the newest install-cache copy, or an unparseable marketplace plugin version (`omp.marketplace`, CDT-551; never FAIL) |
| **SKIP** | Probe tool for that check absent; dev-only check in consumer; `transcript.mirror_lag` when not opted-in, `python3` absent, or `transcript-sync.sh` missing; `intercom.daemon` when `config.json` or docker CLI is absent; `intercom.away` / `intercom.topics` / `intercom.spool` when `config.json` is absent; `intercom.topics` when `jq` is absent; `intercom.poller_stale` when docker CLI, config, or compose identity is absent; `omp.*` when the omp CLI is absent (not an omp host); `omp.marketplace` when no dev-team marketplace clone exists under the marketplaces root |
| **PASS** | Invariant holds |

Uninitialized memory is **WARN not FAIL** — fix-it is `/setup team`.

## `--fix` allowlist

Only these repairs (idempotent; announced; TTY confirms; non-TTY applies). `--only` limits the repairs to the selected check. `--force` clears a fresh `distilling_lock`.

1. Clear a **stale** `distilling_lock` (`distill-<epoch>-<pid>` older than 1800s, the same literal as `distill-lock.sh`). A fresh lock stays. `--force` clears it anyway. Owning check: `worktree.distill_lock`.
2. Remove **STALE** (per SPEC-016 TTL) `.wt-lock` files — never worktree dirs, never FRESH locks. Owning check: `worktree.locks`.
3. Sweep `$MROOT/.claude/handoff/cache/*.tmp`. Owning check: `handoff.tmp` (full run, or `--only handoff.tmp`).

MUST NOT touch `settings.json`, schema, manifests, CHANGELOG, Model map JSON, or create memory/hooks. MUST NOT create or remove `state/away`, rewrite `topics.json`, create spool dirs, restart the intercom daemon, or write slack state. MUST NOT write omp config or any omp host state.

## Single-source expectations

| Expectation | Source |
|-------------|--------|
| Version triplet | SPEC-002 / files themselves |
| Hook set + hygiene (managed-only) | `skills/init-orchestration` templates (`EXPECTED_HOOK_SCRIPTS`) |
| WT lock TTL | `WT_LOCK_TTL_SECONDS` + `worktree-lib.sh` |
| Plugin resolve | `skills/plugin-dir.sh` subprocess |
| schema_version expected | `skills/memory-store/schema.sql` seed |
| Transcript lag | `transcript-sync --check` stdout (SPEC-036 M11) |
| Intercom layout + Away | SPEC-038 (`INTERCOM_STATE_ROOT`, `state/away`, `topics.json`, spool); FRESH `.wt-lock` via `worktree-lib.sh status` (SPEC-016) |

## Scope

- **Display / diagnose only** in default mode — MUST NOT write under `.claude/`,
  mutate `memory.db` (except the `--fix` distilling_lock clear), or call network.
- **Worktree-aware** — resolves `$MROOT` via `git rev-parse --git-common-dir`.
- `transcript.mirror_lag` (group `transcript`) is WARN-never-FAIL; `--fix` does
  not run transcript-sync.
- Instruction-stack hygiene (CLAUDE.md, AGENTS.md, directives) is `/audit`, not
  this battery.
- Future `/release` preflight adoption is deferred (SPEC-010 revision).
- The gate override is `--skip-doctor` on the setup subs (SPEC-022 M6c); doctor
  stays a pure diagnostic — callers own the gate.

## Naming

Plugin command surface: **`dev-team:doctor`**. Claude Code also ships a harness
built-in `/doctor` (harness install health). This battery covers plugin/project
health only and does not shadow the harness command.

## Related

- SPEC-022, SPEC-002, SPEC-005, SPEC-016, SPEC-036, SPEC-038
- `/setup team`, `/setup orchestration`, `/release`, `/memory distill --force`
- `bash skills/transcript-mirror/transcript-sync.sh` (opted-in `transcript.mirror_lag` fix-it)
- `/audit` — instruction-stack inventory (not install health)
