# SPEC-022: /doctor — Install & Config Diagnostics

**Status**: ACTIVE
**Category**: core
**Created**: 2026-07-03

**Covers**: `skills/doctor/SKILL.md` (user entry, CDT-708 merge), `skills/doctor/doctor.sh`, `skills/doctor/test.sh`, `skills/doctor/checks/intercom.sh`

---

## Overview

A user-invocable `/doctor` skill (`skills/doctor/SKILL.md`; CDT-708 retired the `commands/doctor.md` host) that diagnoses the install/config health of the plugin and its host project in one pass and prints a PASS/WARN/FAIL table with a concrete fix-it line per finding. The top support burden for plugin consumers is *silent misconfiguration*: version-pair drift (`plugin.json` ↔ `CHANGELOG.md`), a missing `sqlite3` or vec extension quietly degrading memory to `.md` fallback, hooks that were never wired (or wired with worktree-unsafe paths), absent optional deps (`jq`, `python3`, `gh`) invisibly disabling features, stale worktree locks, and plugin-cache resolution surprises. Today each of these is debugged by hand; `/doctor` makes them one command away.

The skill is **read-only by default** — it diagnoses and recommends, it never repairs or bootstraps. An explicit `--fix` mode applies only a narrow allowlist of provably-safe repairs (e.g. clearing a stale `distilling_lock`). Output is dual-mode: a human table, and `--json` with meaningful exit codes so the same battery can gate CI or a future `/release` preflight. The check battery is deterministic bash (no LLM, no network), so results are reproducible. Note: the Claude Code harness ships its own built-in `/doctor` (harness install health); the plugin surface is namespaced (`dev-team:doctor`), covers plugin/project health only, and never attempts to shadow or replace the built-in.

**Boundaries & related specs (conflict scan, 2026-07-03):**
- **SPEC-005 (team bootstrap)** owns all state *creation* via sole entry `/setup`: `/setup team` (DB init, extension downloads, project-init scan, permission sync) and `/setup orchestration` (hooks, sandbox, AGENTS.md emission; protocol body in `skills/init-orchestration`). `/doctor` diagnoses and never bootstraps — when memory/DB/hook state is absent it RECOMMENDS `/setup team` or `/setup orchestration` in its fix-it line and creates nothing itself. There is no `/init-team` or `/init-orchestration` command. `/setup` is the entry.
- **SPEC-002 (plugin infrastructure)** owns the manifest layout, the version-pair rule (`CHANGELOG.md` + `.claude-plugin/plugin.json`; marketplace pins via git refs, not a version field), the settings/sandbox baseline, and the `TaskCompleted` hook contract. `/doctor` verifies conformance *to SPEC-002's rules* — it MUST NOT define its own versioning, settings, or hook policy.
- **SPEC-004 / SPEC-007 (memory storage & distillation)** own the DB schema, `schema_version`, migrations (`migrate-v2.sh`), and the `config` table including the protected keys `distilling_lock` / `schema_version`. `/doctor` reads (SELECT-only) and never migrates; the single permitted write near this domain is the `--fix` stale-lock clear. A fresh lock stays unless `--force`. The age rule is the `distill-<epoch>-<pid>` shape from `distill-lock.sh` (1800s, the same literal; doctor does not read a private TTL env).
- **SPEC-016 (worktree isolation)** owns `.worktrees/<slug>` layout, the `.wt-lock` format, and the FRESH/STALE verdict (`WT_LOCK_TTL_SECONDS`, default 21600 s). `/doctor` evaluates lock staleness using SPEC-016's exact rule (reusing `worktree-lib.sh` where it needs an authoritative answer) and MUST NOT invent a second staleness heuristic; worktree removal is always delegated to `worktree-lib.sh release`.
- **SPEC-010 (code review & release)** owns `/release`. Adopting `/doctor` as a `/release` preflight gate is a future SPEC-010 revision (see Open Questions), not something this spec wires in.

**Out of scope:** repairs beyond the `--fix` allowlist, network liveness probes (embedding endpoints, GitHub reachability), schema migration, version bumping, diagnosing the Claude Code harness itself (the built-in `/doctor`'s job), performance profiling, and telemetry.

---

## MUST

- **M1 — Read-only by default.** A default `/doctor` invocation MUST perform zero writes: no file or directory creation, no DB writes (SELECT/PRAGMA only against `memory.db`), no `settings.json` mutation, no git mutation, no network calls. Extension-load probes MUST run against a scratch in-memory DB (`sqlite3 :memory:`), never against the project's `memory.db`.
- **M2 — Full check battery.** A single run MUST execute at least these check groups: **(a) version pair** — `CHANGELOG.md` latest `### vX.Y.Z` heading vs `plugin.json` `version`, evaluated against the *resolved* plugin install (dev checkout or cache) per SPEC-002's rule (`marketplace.json` is not version-synced); **(b) memory stack** — `sqlite3` presence, `memory.db` existence, `schema_version` value vs the current expected schema, optional extensions (sqlite-vec / lembed) loadable, and embedding-config coherence (mode `remote` requires a non-empty `EMBEDDING_URL` and its host in the sandbox network allowlist (exact host, `host:port`, or a DNS label boundary: entry `a.io` matches `api.a.io` and does not match `evil-a.io.attacker.net` or `nota.io`; a `*.suffix` entry matches a host that ends in `.suffix`); mode `lembed` requires extension + GGUF present); **(c) hooks wiring** — project `.claude/settings.json` hooks vs the canonical set `/setup orchestration` emits from init-orch **templates**, plus **managed-only** hook hygiene (M2c″: managed commands `${CLAUDE_PROJECT_DIR}`-anchored, no pipe operators, referenced scripts exist and are executable **after setup**); **(d) settings sanity** — valid JSON, `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS` present when team memory is initialized, and coherence warnings (e.g. `bypassPermissions` or shipped `dontAsk` with sandbox disabled); functional sandbox runtime probe (check id `settings.sandbox_runtime`): when `sandbox.enabled` is true, execute a ≤3s offline bwrap minimal-init+`true` probe; WARN never FAIL if init fails or bwrap absent; SKIP when sandbox not enabled, settings unparseable/absent, or non-Linux; nested-session probe failure MUST WARN with nested caveat (MUST NOT silent PASS/SKIP); stronger detail when `defaultMode` is `bypassPermissions`|`dontAsk`|`auto`; MUST NOT write project state; **(e) optional dependencies** — `jq`, `python3`, `gh`, each reported with a named per-feature impact statement (e.g. "no gh → ci-watch / gh-backed release steps unavailable"); **(f) worktree state** — stale `.worktrees/` entries, `.wt-lock` FRESH/STALE per SPEC-016's TTL rule, orphaned locks (lock without a registered git worktree and vice versa), and a held `distilling_lock`; **(g) plugin cache resolution** — resolve a known relpath via `skills/plugin-dir.sh` and report which tier answered (dev checkout / marketplace clone / versioned cache / find-fallback) or its not-found exit 3; **(h) transcript mirror lag** — check id `transcript.mirror_lag` (group `transcript`) per M2h (SPEC-036 M11 / CDT-221); **(i) Model map** — check id `models.map` (group `config`) per M2i (SPEC-037 M19 / CDT-228).
- **M2c′ — Hooks expected after setup; never FAIL for untracked package hooks (CDT-54).** Hook presence/executability checks apply to the **consumer project path** (`.claude/hooks/*` under the resolved project root) **after** `/setup orchestration` (or equivalent emit). Absence of live hooks when orchestration has never been run MUST surface as WARN (or FAIL only when settings **wire** a hook that points at a missing script — same M3 hard-invariant rule). Doctor MUST **NOT** FAIL solely because package-tracked live hooks under the plugin repo's `.claude/hooks/` are missing (live hooks are generated+gitignored, not package product). Dual-copy template-vs-live drift against tracked package hooks is not a FAIL class.
- **M2c″ — `hooks.hygiene` is managed-only (CDT-77).** Hygiene findings (unanchored path, pipe operator, missing script, non-executable script) apply **only** to **managed** hook commands. A command is managed iff it references `.claude/hooks/<basename>.sh` where `<basename>` (without `.sh`) is in the expected-script set derived by `parse_expected_hooks` from init-orch templates (`EXPECTED_HOOK_SCRIPTS` — same SoT as `hooks.events` / M9). User-owned commands (pathless tools like `go vet` / `cat AGENTS.md`, or `.claude/hooks/<name>.sh` whose basename is **not** in that set) MUST NOT produce WARN/FAIL under `hooks.hygiene` and MUST NOT receive a `/setup orchestration` fix-it. Setup fix-its remain only for managed findings that setup can remediate (honesty with M4). Severity order for managed findings: missing FAIL → nonexec WARN (the hook runs as `bash <script>`, so a missing exec bit is not a hard fail) → pipe WARN → unanchored WARN → PASS.
- **M2h — `transcript.mirror_lag` (CDT-221 / SPEC-036 M11).** Check id `transcript.mirror_lag`, group `transcript`. Opt-in iff any `hooks.*.command` contains `transcript-mirror.sh` in `$MROOT/.claude/settings.json` or `settings.local.json` (also the worktree root's `.claude/` copies when present). When opted-in, default `/doctor` and `--json` MUST invoke `skills/transcript-mirror/transcript-sync.sh --check --cwd <git-show-toplevel-or-pwd>` only (MUST NOT invoke transcript-sync without `--check`). SoT is `--check` stdout lines `sid=… status=…` — doctor MUST NOT invent a second lag heuristic and MUST NOT treat `--check` rc as FAIL (`--check` always exits 0). Mapping: any cwd-bucket target `status=missing` or `status=lag` → WARN; all cwd targets `ok` or `in-progress` (or zero targets) → PASS; not opted-in → SKIP; `python3` or the transcript-sync helper absent → SKIP. WARN never FAIL. `status=in-progress` is not lag (MUST NOT WARN). Hook write miss (no sid dir and no `.errors.log` line) is still `missing` → WARN when opted-in. Scope: WARN/PASS only for sessions locatable in this project's cwd buckets (Claude project dir + Grok cwd bucket). Global store sid dirs from other projects MUST NOT affect this check. Fix-it MUST be one copy-pasteable `bash skills/transcript-mirror/transcript-sync.sh` invocation and MUST NOT be `/setup team` or `/setup orchestration`. `--fix` MUST NOT add transcript-sync (allowlist unchanged). Doctor MUST NOT add the recorder or SessionEnd to `EXPECTED_HOOK_*` / `hooks.events`. `hooks.hygiene` stays silent for `transcript-mirror.sh` (user-owned). Honor `TRANSCRIPT_MIRROR_ROOT` / `HOME` / `GROK_SESSIONS_DIR` by passing them through to `--check`.
- **M2i — `models.map` (CDT-228 / SPEC-037 M19).** Check id `models.map`, group `config`. Scan the three Model map paths (local `$MROOT/.claude/dev-team/models.local.json`, repo `$MROOT/.claude/dev-team/models.json`, global `~/.claude/dev-team/models.json`). No files at any path → SKIP. All present files valid JSON + `agents` object + values non-empty strings + keys in the mappable set → PASS. Unparseable JSON / `agents` not an object / bad value / unknown key / `jq` missing → WARN (never FAIL). A `qa` or `council-judge` override present → WARN (SPEC-037 M9 text). `--fix` MUST NOT rewrite any map file (not on the M7 allowlist). WARN MUST NOT block `/setup team` (doctor exit 1, not 2). Fix-it MUST be `/setup models` (or `Install jq` when `jq` is absent).
- **M2j — `memory.embed_errors` (WP 1-13 / CDT-262 / SPEC-004).** Check id `memory.embed_errors`, group `memory`. Read `<MROOT>/.claude/memory/.errors.log` (M1: read-only) and count the lines whose second field is `embed` with `embed_error_count` from `skills/memory-store/embed-common.sh` (`embed-one.sh` and `migrate-md.sh` append `<UTC ts> embed <site> <detail>` for every failed embed). `memory.db` absent → SKIP; a log present and `awk` or `embed-common.sh` absent → SKIP. Log absent or zero embed lines → PASS. One or more embed lines → WARN, never FAIL (M3): detail `N embed error(s) in .claude/memory/.errors.log (last: <ts>) — …`, and one fix-it that names the log file. The check MUST NOT print a log line's `<detail>` (it is sqlite error text and can quote memory content) and MUST NOT write or delete the log. WARN MUST NOT block `/setup team` (doctor exit 1, not 2).
- **M2k — Intercom/away surface (CDT-532).** Group `intercom` (existing CDT-509 ids stay). New check ids: `intercom.away`, `intercom.topics`, `intercom.spool`, `intercom.poller_stale`, `intercom.slack`. WARN-never-FAIL. Read-only. `--fix` MUST NOT repair any of them. State root is `INTERCOM_STATE_ROOT` (default `~/.claude/telegram-router`), never `$MROOT/.claude/telegram-router`. `config.json` absent → SKIP for away/topics/spool (same skip gate as `intercom.daemon`). Away reads `state/away`: absent → PASS `away: off`; numeric epoch → report `away: on` and age; non-numeric → WARN; on plus a FRESH SPEC-016 `.wt-lock` under `$MROOT/.worktrees/` → WARN routing-mismatch. `topics.json` must be a parseable JSON object (`jq` absent → SKIP). `spool/` existence and writability via `[ -w ]` only (MUST NOT mkdir/touch). `intercom.poller_stale`: compose identity running → compare `skills/intercom/poller.sh` at the container `/plugin` bind-mount Source vs `$PLUGIN_ROOT/skills/intercom/poller.sh`; byte-differ → WARN; identity/docker/config absent → SKIP; inspect-only (MUST NOT `docker pull`/`docker run`/`docker exec`). `intercom.slack`: `/setup slack` stub posture (PASS with stub detail; MUST NOT probe slack daemons or slack state). Human and `--json` output MUST NOT contain the contents of `~/.config/telegram/bot_token`.
- **M3 — Optional-dep absence is WARN, never FAIL.** Severity semantics: FAIL is reserved for broken hard invariants (version-pair drift, unparseable plugin/settings JSON, `schema_version` mismatch, a wired **managed** hook pointing at a nonexistent script). The absence of any OPTIONAL dependency or opt-in feature MUST surface as WARN accompanied by its impact statement — an otherwise-healthy project missing all optional deps MUST exit with zero FAILs. `transcript.mirror_lag` (M2h) is WARN-never-FAIL: opted-in lag/missing is not a hard invariant. `models.map` (M2i) is WARN-never-FAIL. `intercom.away` / `intercom.topics` / `intercom.spool` / `intercom.poller_stale` / `intercom.slack` (M2k) are WARN-never-FAIL.
- **M4 — Fix-it line per finding.** Every WARN and FAIL row MUST carry exactly one concrete, copy-pasteable remediation — a command (`/setup team`, `/setup orchestration`, `/setup models`, `/release`, `/memory distill --force`, `bash skills/worktree-lib.sh release <slug>`, `bash skills/transcript-mirror/transcript-sync.sh`) or a one-line instruction. Never a vague "check your configuration". `/setup orchestration` fix-its for hook hygiene MUST only appear when the finding is on a managed command (M2c″) — setup deliberately leaves user-owned hooks alone. `transcript.mirror_lag` fix-it MUST be a transcript-sync invocation and MUST NOT be `/setup team` or `/setup orchestration`.
- **M5 — Dual output.** Default output is a human table (one row per check: STATUS / check id / one-line detail, fix-it lines beneath WARN/FAIL rows, and a `N pass / N warn / N fail / N skip` summary footer). `--json` MUST emit a single stable JSON document on stdout — top-level `{doctor_schema, plugin_version, resolved_tier, checks[], summary}` with per-check `{id, group, status, detail, fixit}` (`fixit` null on PASS) — evolving additively only. Stdout discipline: with `--json`, stdout carries only the JSON payload; all diagnostics go to stderr.
- **M6 — Exit-code contract.** Exactly: `0` = all executed checks PASS; `1` = at least one WARN, no FAIL; `2` = at least one FAIL; `64` = usage error. SKIPped checks (probe tool absent) MUST NOT affect the exit code — the missing tool is already its own WARN. This tri-state lets callers choose their gate threshold (`doctor` for strict, `[ $? -le 1 ]` for FAIL-only).
- **M6b — Callers MAY gate on exit code (CDT-51).** Bootstrap and other install surfaces (SPEC-005 `/setup team` / `/setup orchestration`) MAY hard-gate on doctor exit codes — treat exit ≤ 1 as proceed and exit 2 as block. Gating is the **caller's** responsibility; doctor remains a pure diagnostic (see M8). Marketplace install MUST NOT hard-gate. Soft-advisory callers (e.g. `/setup project`) MAY recommend doctor without blocking. Bootstrap callers that hard-gate (SPEC-005) MUST invoke doctor with `--gate` matching the sub being run so M6c self-remediation applies; bare doctor stays the strict diagnostic.
- **M6c — Gate-mode self-remediation (CDT-67).**
  `doctor.sh` MUST accept `--gate=<orchestration|team>` (exact tokens; other values → exit 64).
  When `--gate=G` is set, for each FAIL row whose fixit string, after trimming leading/trailing
  whitespace, equals the gate command string C(G) exactly — where C(orchestration)="/setup
  orchestration" and C(team)="/setup team" — that row is self-remediating:
  - status MUST remain FAIL (MUST NOT demote to WARN/PASS/SKIP)
  - human output MUST annotate the row as waived under the active gate
  - JSON MAY add optional boolean `gate_waived=true` on the check object (additive; omit or
    false when not waived / bare run)
  - self-remediating FAILs MUST NOT contribute to exit 2
  Exit under `--gate`: 2 iff ≥1 non-self-remediating FAIL; else 1 if ≥1 WARN or ≥1
  self-remediating FAIL; else 0. Bare (no `--gate`) exit contract remains M6 (any FAIL → 2).
  Cross-command: `--gate=orchestration` MUST NOT waive fixit "/setup team" and vice versa.
  Invalid/unknown `--gate` value MUST exit 64. `--skip-doctor` remains a caller concern (M6b).
- **M7 — `--fix` is a narrow, enumerated allowlist.** `--fix` MUST apply only repairs from an allowlist enumerated in the skill doc (`skills/doctor/SKILL.md`), where every entry is (i) idempotent, (ii) destructive only to derived or stale state, and (iii) announced (intent printed) before it runs, with confirmation required when stdin is a TTY. Initial allowlist: clear a stale `distilling_lock` (`distill-<epoch>-<pid>` older than 1800s, the same literal as `distill-lock.sh`; a fresh lock stays unless `--force`), remove a STALE-per-SPEC-016 `.wt-lock`, and sweep orphaned `*.tmp` files in `.claude/handoff/cache/`. `--only <id|group>` limits repairs to the owning check (`worktree.distill_lock`, `worktree.locks`, `handoff.tmp`). MUST NOT add transcript-sync (SPEC-036 M11 / M2h). MUST NOT rewrite the Model map (M2i / SPEC-037). MUST NOT add away, topics, spool, poller-stale, or slack repairs (M2k / CDT-532). Everything else stays a fix-it recommendation.
- **M8 — MUST NOT repair beyond the allowlist or bootstrap anything.** `/doctor` (plugin surface **`dev-team:doctor`**) MUST NOT: create or initialize memory directories, DBs, or hooks; run or trigger schema migrations; download extensions; bump versions or edit `CHANGELOG.md`/manifests; write `.claude/settings.json` (hook-path repairs are a fix-it pointing at re-running `/setup orchestration`, which owns the rewrite rules); or shadow the Claude Code harness built-in `/doctor` (harness install health — distinct command). Bootstrap is SPEC-005's job in both modes, including `--fix`. Being used as a gate by callers does **not** grant doctor bootstrap rights.
- **M9 — Single source of truth for expectations.** Expected states MUST be derived from their owning artifact, never from a second hand-maintained list inside `/doctor`: the expected hook set comes from `skills/init-orchestration` **templates** (template SoT per SPEC-002/SPEC-005; dual-copy live-hook gate retired — any remaining template-internal checks MUST NOT require tracked package live files); worktree staleness from SPEC-016's TTL rule (honoring `WT_LOCK_TTL_SECONDS`); plugin resolution by invoking `skills/plugin-dir.sh` as a subprocess (never a private re-implementation of its 3-tier algorithm); version rules from SPEC-002; transcript lag from `transcript-sync --check` stdout (SPEC-036 M11 — never a private freshness/cursor heuristic); Intercom layout from SPEC-038 (`INTERCOM_STATE_ROOT`, `state/away`, `topics.json`, spool) and FRESH `.wt-lock` from SPEC-016 (M2k — never a second state-root or lock-TTL heuristic). If a canonical set changes, `/doctor`'s expectation follows without editing `/doctor`.
- **M10 — The doctor never crashes on the disease.** `/doctor` itself MUST require only `bash`, `git`, and coreutils. When a tool a check depends on is absent (`sqlite3`, `jq`, `python3`), the dependent check reports SKIP (or the documented degraded state, e.g. ".md fallback mode active") and the run continues to a full table and a valid exit code — a missing dependency MUST NOT abort the battery.
- **M11 — Worktree- and consumer-aware.** `/doctor` MUST resolve the project root via the worktree-aware formula (`git rev-parse --git-common-dir`) so it reads shared state correctly from inside `.worktrees/<slug>`, and MUST run meaningfully in both the dev checkout and a consumer project with a cache-installed plugin. Dev-repo-only template hygiene (if any residual check remains) MUST NOT produce WARN/FAIL in a consumer project; package absence of tracked live hooks MUST NOT FAIL anywhere (M2c′).
- **M12 — Deterministic and offline.** The battery MUST be LLM-free and MUST NOT make network calls in any mode (default or `--fix`); remote-embedding health is checked as *config coherence* (M2b), not endpoint liveness. Two consecutive runs on unchanged state MUST produce identical results and exit codes.

---

## SHOULD

- SHOULD print the resolved plugin version and install tier (dev checkout / cache path) in the report header — the first thing support triage needs.
- SHOULD structure checks as small registered bash functions (`id`, `group`, `run`) so new specs can add checks without restructuring the command; a future SPEC-0NN adds a check by appending a function, not editing the table renderer.
- SHOULD support `--only <check-id|group>` for a fast focused re-run after applying a fix.
- SHOULD complete in a few seconds on a typical project — no long probes, no full-DB scans (use counts/PRAGMAs).
- SHOULD, once the exit-code contract has proven stable across a release cycle, be proposed as a `/release` preflight step via a SPEC-010 revision (tracked in Open Questions, not wired by this spec).
---

## Test

1. **Read-only proof (M1):** snapshot mtimes + hashes of `.claude/`, `memory.db`, and `settings.json`; run default `/doctor` on a healthy project; assert the snapshot is byte-identical and no new files exist.
2. **Version drift (M2a):** against a fixture where `plugin.json` and `CHANGELOG.md` versions differ → FAIL row naming the version pair and the mismatched values, fix-it referencing `/release` (dev) or plugin update (consumer); exit `2`. Missing or present `marketplace.json` `plugins[].version` MUST NOT alone cause FAIL.
3. **Uninitialized memory (M2b, M3, M4):** in a project that never ran `/setup team` → memory checks WARN (not FAIL) and the fix-it line is `/setup team`; exit `1`.
4. **Extension degradation (M2b, M3):** `sqlite3` present but vec extension absent → WARN naming the impact ("semantic search degraded to keyword"); extension probe ran against `:memory:`, not `memory.db`.
5. **Hook drift (M2c, M2c′, M2c″, M9):** remove the `TaskCompleted` entry from `.claude/settings.json` → FAIL naming the missing hook with fix-it `/setup orchestration`; a **managed** hook wired as `bash .claude/hooks/<expected>.sh` (worktree-unsafe, un-anchored) → WARN citing the `${CLAUDE_PROJECT_DIR}` rule with fix-it `/setup orchestration`; user pathless hooks (`go vet`, `cat AGENTS.md`) alongside clean managed hooks → `hooks.hygiene` PASS (no permanent WARN); user custom `.claude/hooks/custom.sh` (basename ∉ expected set) missing/unanchored → no hygiene FAIL/WARN and no setup fix-it; changing the canonical set in `skills/init-orchestration` templates changes `/doctor`'s expectation with no edit to `/doctor` itself; package missing tracked live hooks alone → no FAIL (M2c′).
6. **Optional deps (M2e, M3):** run with a PATH stripped of `jq`, `python3`, `gh` → three WARNs each carrying a named feature impact, zero FAILs on an otherwise-healthy project; exit `1`.
7. **Worktree staleness (M2f, M9):** craft a `.wt-lock` older than the TTL → WARN "stale"; a fresh lock → no finding; the verdict flips when `WT_LOCK_TTL_SECONDS` is overridden, proving SPEC-016's rule (not a private heuristic) decides.
8. **Cache resolution (M2g):** report names the tier that resolved a known relpath via `plugin-dir.sh`; with an unresolvable relpath the check reflects `plugin-dir.sh` exit `3` rather than crashing.
9. **JSON output (M5):** `--json | jq .` parses; stdout contains only the JSON document; every non-PASS check carries a non-null `fixit`; `doctor_schema`, `plugin_version`, `resolved_tier`, and `summary` counts are present and correct.
10. **Exit codes (M6):** healthy project → `0`; WARN-only → `1`; any FAIL → `2`; unknown flag → `64` with usage on stderr.
11. **Fix scope (M7, M8):** seed a stale `distilling_lock` → `--fix` prints intent, clears it (config value back to `''`), and a second `--fix` run is a no-op; a fresh lock stays unless `--force`; `--fix --only worktree.distill_lock` does not remove a `.wt-lock` or a handoff `*.tmp`; hash-compare proves `--fix` never touched `settings.json`, schema, manifests, or `CHANGELOG.md`. A managed hook script that is not executable → `hooks.hygiene` WARN (not FAIL), exit 1, fix-it names `chmod`.
12. **Never bootstraps (M8):** run default and `--fix` modes in a bare project → no `.claude/memory/`, no `memory.db`, no hooks created; the report recommends `/setup team` / `/setup orchestration` instead.
13. **Degraded doctor (M10):** run with `sqlite3` and `jq` absent → the battery completes, dependent checks show SKIP/degraded-state, the table and exit code are still produced.
14. **Worktree + consumer context (M11):** run from inside `.worktrees/<slug>` → shared state resolved via the git-common-dir formula; run in a consumer project with a cache-installed plugin → no dev-repo-only findings appear.
15. **Determinism/offline (M12):** two consecutive runs on unchanged state produce byte-identical `--json` output; running with networking disabled produces the same result. Fixtures for `transcript.mirror_lag` MUST age sources past the `freshness.sh` 60s in-progress window except the dedicated in-progress case (boundary is SPEC-012's rule, not a doctor clock).
16. **Transcript mirror lag (M2h, M3, M4, M1, M7):** unregistered project → `transcript.mirror_lag` SKIP (healthy T3 stays exit 0). Opted-in + all cwd targets `ok`/`in-progress` → PASS. Opted-in + any cwd `missing` or `lag` → WARN, never FAIL; fix-it is `bash skills/transcript-mirror/transcript-sync.sh` and MUST NOT contain `/setup team` or `/setup orchestration`; bare doctor with only this WARN → exit 1. No sid dir and no `.errors.log` line still WARNs when opted-in. `in-progress` only → PASS. Other-project store sid dirs MUST NOT WARN. Default `/doctor` and `--json` MUST NOT create sid dirs (invoke `--check` only). `--fix` MUST NOT create sid dirs or invoke transcript-sync without `--check`. `python3` or helper absent → SKIP. Dual-host: Claude `*.jsonl` in the project dir AND Grok `chat_history.jsonl` in the cwd bucket. `hooks.hygiene` silent when `transcript-mirror.sh` is a second Stop command. `EXPECTED_HOOK_*` unchanged.
17. **Model map (M2i, M3, M7):** no files at local/repo/global → `models.map` SKIP. Valid JSON + known keys + non-empty strings → PASS. Unparseable / `agents` not object / bad value / unknown key / `jq` missing / `qa` or `council-judge` override → WARN, never FAIL; `--gate=team` with only this WARN → exit 1. `--fix` MUST NOT rewrite the map. `--only config` is a known group.
18. **Embed errors (M2j, M3, M1, M6c):** `memory.db` present and no `.errors.log` → `memory.embed_errors` PASS. A log with two `embed` lines and one foreign line → WARN with count 2, exit 1, a fix-it that names the log, `--gate=team` exit 1 (not 2), and the log byte-identical after the run. A log with no `embed` line → PASS. No `memory.db` → SKIP. The log lines come from the real writer `embed_log_error` (`skills/doctor/test.sh` T25).
19. **Intercom/away surface (M2k, M3, M1, M7):** `config.json` absent → `intercom.away` / `intercom.topics` / `intercom.spool` SKIP, never FAIL. Config present, `state/away` absent → `intercom.away` PASS `away: off`. Numeric epoch, no FRESH `.wt-lock` → PASS `away: on` with age. Away on + FRESH `.wt-lock` → WARN routing-mismatch, never FAIL. Unparseable `topics.json` → WARN. `spool/` missing or not writable → WARN; the check MUST NOT mkdir. Compose identity running with a byte-different `/plugin` `poller.sh` → `intercom.poller_stale` WARN; docker/identity absent → SKIP; source MUST NOT `docker pull`/`run`/`exec`. `intercom.slack` PASS with stub detail. Sentinel body in `bot_token` absent from human and `--json` output. `--fix` MUST NOT write intercom state. `--only intercom` emits the new ids. `--gate=team` with only these WARNs → exit 1.

---

## Validation

- Spec reviewed and promoted to ACTIVE
- Default run proven read-only on a real initialized project (snapshot diff clean)
- All optional deps absent → zero FAILs (WARN-with-impact only)
- Exit-code contract (`0`/`1`/`2`/`64`) verified end-to-end
- `--json` output parses with `jq` and is stable across two unchanged runs
- Expected hook set single-sourced from `skills/init-orchestration` (no duplicated list inside `/doctor`)
- `--fix` allowlist reviewed item-by-item against the M7 safety criteria
- Backlog item `.claude/backlog/doctor-install-diagnostics.md` closed via `/backlog close` (at merge)

---

## Open Questions

- **`/release` preflight adoption:** should `/release` (SPEC-010) hard-gate on `/doctor` exit ≤ 1 once the contract is stable? Owned by a future SPEC-010 revision. **Deferred (CDV-191):** out of scope; do not wire into `/release` on this ticket.
- **Command naming vs the harness built-in:** ~~rename (e.g. `/team-doctor`) before ACTIVE?~~ **RESOLVED (user lock, CDV-191):** keep plugin command `doctor` → namespaced `dev-team:doctor`. Document collision with Claude Code harness built-in `/doctor` in command docs + overview (already noted). Do **not** rename to `/team-doctor`.
- **Opt-in `--probe` mode:** live network checks (e.g. `EMBEDDING_URL` liveness) are excluded by M12; worth a separate opt-in flag later, or leave to the owning features' own error paths? **Deferred (CDV-191):** out of scope; leave as future OQ — no live network probes this ticket.
- **`distilling_lock` repair home:** keep the clear in `--fix`, or delegate entirely to `/memory distill --force` to avoid two clearing paths? Current answer: `--fix` clears a stale lock; `--force` clears a fresh lock. A fresh lock is not cleared by a non-TTY `--fix`.

---

## Version History

| Date | Change |
|------|--------|
| 2026-11-30 | CDT-708 T13 (spec amendments): `/doctor` is now a user-invocable skill Surface — the overview and M7 name `skills/doctor/SKILL.md` as the command doc (the `commands/doctor.md` host is retired; the naming lock keeping plugin surface `dev-team:doctor` beside the harness built-in is unchanged, OQ-resolved CDV-191). The AC E slack-stub check follows the shipped `intercom.sh` retarget from `commands/setup.md` to `skills/setup/SKILL.md`. |
| 2026-10-08 | CDT-532: **M2k** — Intercom/away surface (`intercom.away`, `intercom.topics`, `intercom.spool`, `intercom.poller_stale`, `intercom.slack`); WARN-never-FAIL; `--fix` unchanged. Test 19. `## Acceptance criteria` / `### CDT-532`. Status stays ACTIVE. |
| 2026-10-02 | CDT-371 / CDT-391: Covers is a header line. `/init-team` and `/init-orchestration` are not commands. |
| 2026-10-01 | WP 4-09 (`wp-4-09-debug-doctor`; CDT-407, CDT-279 `[08 F14]` `[08 F23]` `[08 X4]`, rv-w2-38). **M2b** host match is exact, `host:port`, or a DNS label boundary. **M2c″** nonexec is WARN. **M2g** `resolved_tier` includes `marketplace`. **M7** `--fix` clears a stale `distilling_lock` only, unless `--force`; `--only` limits each repair. Test 11 amended. Status stays ACTIVE. |
| 2026-09-30 | WP 1-13 (`wp-1-13-setup-team-lembed`; CDT-262): **M2j** — `memory.embed_errors` (group `memory`). Counts (with `embed_error_count` from `embed-common.sh`) the `embed` lines of `<MROOT>/.claude/memory/.errors.log` that `embed-one.sh` and `migrate-md.sh` append for every failed embed (SPEC-004); PASS / WARN / SKIP, never FAIL; read-only; prints no log detail. Test 18. Status stays ACTIVE. |
| 2026-08-26 | CDT-228: **M2i** — `models.map` (group `config`); WARN never FAIL; `--fix` MUST NOT rewrite the map. Test 17. Status stays ACTIVE. |
| 2026-08-25 | CDT-221: **M2h** — `transcript.mirror_lag` (group `transcript`); maps `transcript-sync --check` stdout; WARN never FAIL; `--fix` allowlist unchanged. Test 16. Status stays ACTIVE. |
| 2026-08-06 | CDT-131: M2a version check is a **pair** (plugin.json ↔ CHANGELOG); marketplace `plugins[].version` no longer required. Check id remains `version.triplet` for caller stability; detail text describes the pair. |
| 2026-07-22 | CDT-77: **M2c″** — `hooks.hygiene` managed-only (EXPECTED_HOOK_SCRIPTS identity; user-owned pathless/custom silent); M4 honesty: `/setup orchestration` fix-it only for managed findings; Test 5 amended. Status stays ACTIVE. |
| 2026-07-22 | CDT-78: **settings.sandbox_runtime** functional bwrap init probe (WARN-only; config coherence unchanged). Status stays ACTIVE. |
| 2026-07-22 | CDT-51 / CDT-46-C5: **M6b** — callers MAY gate on exit codes (≤1 proceed, 2 block); doctor stays non-bootstrap (M8); harness `/doctor` vs `dev-team:doctor` disambiguation restated; fix-it pointer `/setup orchestration`. Status stays ACTIVE. |
| 2026-07-22 | CDT-54 / CDT-46-C8: **M2c′** — hooks expected on project path after `/setup orchestration`; no FAIL for missing package-tracked live hooks; M9 SoT = init-orch templates only (dual-copy gate retired). Status stays ACTIVE. |
| 2026-07-22 | CDT-53 reflect: primary fix-it / bootstrap entry names → `/setup team` · `/setup orchestration` (stubs until v1.1). Status stays ACTIVE. |
| 2026-07-22 | CDT-67: **M6c** gate-mode self-remediation (`--gate=orchestration|team`; exact fixit match; status stays FAIL; waived FAILs exit 1 not 2); M6b caller `--gate` pointer. Status stays ACTIVE. |
| 2026-07-21 | CDT-46-C2: removed the `deps.opencode` / `deps.bwrap` optional-dep checks and the `LOCAL_AGENT` preflight surface (SPEC-019 deprecated + local-agent surfaces excised at v1.0.0). Optional-deps set is now `jq` / `python3` / `gh`; dropped the SPEC-019 boundary bullet and cross-reference. Status stays ACTIVE. |
| 2026-07-14 | ACTIVE (CDV-191): `commands/doctor.md` + `skills/doctor/doctor.sh` + test harness; naming lock `dev-team:doctor`; OQs deferred (`/release` preflight, `--probe`) |
| 2026-07-03 | Initial DRAFT — ideation wave 2 |

## Acceptance criteria

### CDT-532

- **A.** Check id `intercom.away` (group `intercom`) reads `state/away` under
  `INTERCOM_STATE_ROOT` (default `~/.claude/telegram-router`), not
  `$MROOT/.claude/telegram-router`. `config.json` absent → SKIP. File absent →
  PASS `away: off`. File present with a numeric epoch → report `away: on` and
  age in seconds. Non-numeric contents → WARN. Away on plus at least one FRESH
  SPEC-016 `.wt-lock` under `$MROOT/.worktrees/` → WARN naming routing-mismatch
  risk. WARN-never-FAIL. Read-only. `--fix` MUST NOT create or remove
  `state/away`.
  Verify: bash skills/doctor/test.sh
- **B.** Check id `intercom.topics` (group `intercom`): `config.json` absent →
  SKIP. `jq` absent → SKIP. `topics.json` absent, unparseable, or not a JSON
  object → WARN, never FAIL. Parseable object → PASS. Read-only. `--fix` MUST
  NOT rewrite `topics.json`.
  Verify: bash skills/doctor/test.sh
- **C.** Check id `intercom.spool` (group `intercom`): `config.json` absent →
  SKIP. `spool/` missing or not writable by the current uid → WARN, never FAIL.
  Probe is `[ -d ]` / `[ -w ]` only — MUST NOT mkdir, touch, or chmod. Present
  and writable → PASS. `--fix` MUST NOT create spool dirs.
  Verify: bash skills/doctor/test.sh
- **D.** Check id `intercom.poller_stale` (group `intercom`): when compose
  project `intercom` identity is running, compare `skills/intercom/poller.sh`
  at the container `/plugin` bind-mount Source with
  `$PLUGIN_ROOT/skills/intercom/poller.sh`. Byte-differ → WARN (stale poller).
  Byte-equal → PASS. Docker CLI, config, or identity not running → SKIP.
  Inspect-only: MUST NOT `docker pull`, `docker run`, or `docker exec`.
  WARN-never-FAIL. `--fix` MUST NOT restart the daemon.
  Verify: bash skills/doctor/test.sh
- **E.** Check id `intercom.slack` (group `intercom`) reports the `/setup slack`
  stub posture (`Slack ships in v1.1/v2.`). PASS with stub detail. MUST NOT
  look for slack daemons, slack compose projects, or slack state files.
  `skills/setup/SKILL.md` absent or missing the stub sentence → WARN, never FAIL.
  `--fix` MUST NOT write slack state.
  Verify: bash skills/doctor/test.sh
- **F.** Default `/doctor` and `--json` remain read-only for A–E (M1): intercom
  state, `topics.json`, spool paths, compose project `intercom`, and
  `~/.config/telegram/bot_token` are byte-identical after the run. Human and
  `--json` output MUST NOT contain the contents of that `bot_token` file
  (plant a sentinel body; assert absent from stdout and stderr). M7 allowlist
  is unchanged: `--fix` MUST NOT add away, topics, spool, poller-stale, or
  slack repairs. `--gate=team` with only these WARNs exits 1, not 2.
  Verify: bash skills/doctor/test.sh
- **G.** `--only intercom` runs the existing CDT-509 checks plus A–E. `--json`
  includes ids `intercom.away`, `intercom.topics`, `intercom.spool`,
  `intercom.poller_stale`, and `intercom.slack` with group `intercom`. Schema
  stays `doctor_schema: "1"` (additive ids only).
  Verify: bash skills/doctor/test.sh
- **H.** [process] `bash tools/run-all-tests.sh` exits 0; skill-lint (SPEC-021),
  smoke (SPEC-030), and docs-drift pass. Release bump is patch (no new
  user-invocable Surface, SPEC-010 B). Never print the `bot_token` file body. Never commit
  `.claude/backlog` or `.claude/epics`.

## Cross-references

- **SPEC-002** — Plugin Infrastructure: version-pair rule, manifest layout, settings/sandbox baseline, `TaskCompleted` hook contract (`/doctor` verifies, never redefines).
- **SPEC-005** — Team Bootstrap: `/setup team` + `/setup orchestration` own all creation/repair of memory, extensions, and hooks (`/doctor` recommends, never bootstraps).
- **SPEC-004 / SPEC-007** — Memory Storage & Distillation: schema, `schema_version`, migrations, protected config keys (`/doctor` is SELECT-only; stale-lock clear uses the `distill-lock.sh` age rule; `--force` clears a fresh lock).
- **SPEC-010** — Code Review & Release: `/release` owns version bumping; future preflight adoption tracked in Open Questions.
- **SPEC-016** — Worktree Isolation: `.wt-lock` format + TTL staleness rule; removals delegate to `worktree-lib.sh release`.
- **SPEC-036** — Transcript Mirror: `transcript-sync --check` is the lag SoT; doctor MUST NOT extend `EXPECTED_HOOK_*`.
- **SPEC-037** — Per-agent Model map: `models.map` diagnoses the three layer files; doctor MUST NOT rewrite them.
- **SPEC-038** — Intercom spool: state layout, Away mode, compose project `intercom`; M2k reads that layout and MUST NOT redefine it.
- Backlog: `.claude/backlog/doctor-install-diagnostics.md` (banked 2026-07-03; this spec is its "Goal" realized as a DRAFT).
