---
scope: "plan"
preset: "generic"
output_shape: "verdict[]"
created_at: "2026-12-25T18:01:10Z"
verification_mode: "full"
council_tier: "full"
concurrency: "3"
grading_reason: "ungraded: no tier supplied (default full)"
---

# Council Verdict Report

## Summary


This report documents an adversarial council tribunal run against the scope
`plan` using preset `generic` at council tier `full`.
Investigators gathered raw tool-call evidence for each extracted claim; when
Phase 4 ran, a Prosecutor and Devil's Advocate wrote adversarial briefs over
that evidence (the Prosecutor Brief and Devil's Advocate Brief sections below
record this run's status); the Council Judge — structurally
forbidden from running tools — issued verdicts from the fixed taxonomy.
See the Verdicts section for per-claim outcomes and the Audit Trail for any
lines struck for missing or unsupported evidence.

---

## Verdict Summary

| Taxonomy | Count |
|---|---|
| VERIFIED | 8 |
| PARTIALLY_VERIFIED | 1 |
| UNVERIFIED | 0 |
| CONTRADICTED | 1 |
| FABRICATED | 0 |

---

## Scope & Configuration

| Field | Value |
|---|---|
| Scope | `plan` |
| Preset | `generic` |
| Council tier | `full` |
| Investigator flavors | `paranoid-ic, skeptic-ic` |
| Phase 3 (domain specialist) | ELIGIBLE (runtime classify) |
| Claim budget | 10 |
| Claims audited | 10 |
| Timestamp | `2026-12-25T18:01:10Z` |

---

## Extracted Claims

Claims extracted from the subject during Phase 1. Each carries a source
locator (turn ID or file:line) and claim type (factual / causal /
recommendation). When the budget was exceeded, claims were ranked by
load-bearing weight; un-audited claims are listed below the budget cap note.

1. **behavioral** — c0: [forward] run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:21)
2. **behavioral** — c1: [forward] the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:21)
3. **causal** — c2: [forward] when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:19)
4. **factual** — c3: rescue-pointer.sh reads stdin with no `-` file operand on BSD sed (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-`:1)
5. **behavioral** — c4: [forward] a session start is not delayed (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:22)
6. **behavioral** — c5: [forward] a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-` (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:20)
7. **behavioral** — c6: [forward] all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH` (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:20)
8. **behavioral** — c7: [forward] driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:22)
9. **factual** — c8: [forward] the extracted template carries no `-` file operand (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Plan:20)
10. **factual** — c9: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally (source: <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-` > ## Scope notes:28)

---

## Evidence Bundles

Raw tool-call evidence collected by blind investigators (Phase 2). Each
bundle contains a `tool_use_id`, the raw output blob (not paraphrased), a
`file:line` citation, and a reproducible command. Bundles missing a
`tool_use_id` were rejected; those claims are noted in the Audit Trail.

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:22

```
3. **Ship (AC4, AC6):** run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release`; after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself; `caseP21` is a flake to confirm (runner test untouched unless it reproduces locally); decision cards follow the operator answers.

```

Reproducible: `sed -n '22p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_4` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:22

```
3. **Ship (AC4, AC6):** run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release`; after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself; `caseP21` is a flake to confirm (runner test untouched unless it reproduces locally); decision cards follow the operator answers.

```

Reproducible: `sed -n '22p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_5` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:22

```
22:3. **Ship (AC4, AC6):** run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release`; after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself; `caseP21` is a flake to confirm (runner test untouched unless it reproduces locally); decision cards follow the operator answers.
27:- Local proof is Linux only: the sed wrapper that rejects `-` stands in for BSD sed; the macOS lane is driver-verified after push (AC4).
29:- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.

```

Reproducible: `grep -nE 'after push the driver verifies|Local proof is Linux only|Evidence: CI run' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `grep_1` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:22

```
22:3. **Ship (AC4, AC6):** run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release`; after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself; `caseP21` is a flake to confirm (runner test untouched unless it reproduces locally); decision cards follow the operator answers.

```

Reproducible: `grep -n 'after push the driver verifies' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `grep_2` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:29

```
29:- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.

```

Reproducible: `grep -n '^- Evidence:' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_4` — specs/core/SPEC-005-team-bootstrap.md:371

```
371:| 2026-12-25 | CDT-916: scoped (light) — `### CDT-916` AC1–AC6 added: `rescue-pointer.sh` template reads stdin with no `-` file operand on GNU and BSD sed (Step 4f `json_field` and awk fallback), the test suite runs the shell-fallback cases with a sed wrapper that rejects `-`, and CDT-915 timing/argument/no-python behavior is unchanged; patch release with macOS CI green and driver-verified post-deploy local hook refresh. No AC rule removed. Status stays ACTIVE. |

```

Reproducible: `git show feat/CDT-916:specs/core/SPEC-005-team-bootstrap.md | grep -n '| 2026-12-25 | CDT-916:'`

### `bash_5` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:20

```
1. **Fix the Step 4f template (AC1, AC3):** in `skills/init-orchestration/SKILL.md` `json_field`, drop the `"${2:--}"` operand — when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed; keep the file-argument path (`json_field artifact "$MARKER"` etc.) and the 1 s bounded read / argument path unchanged; confirm `rescue_stale_shell` awk names no `-` file or file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:20

```
1. **Fix the Step 4f template (AC1, AC3):** in `skills/init-orchestration/SKILL.md` `json_field`, drop the "${2:--}" operand — when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed; keep the file-argument path (`json_field artifact "$MARKER"` etc.) and the 1 s bounded read / argument path unchanged; confirm `rescue_stale_shell` awk names no `-` file or file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_4` — <repo>/.claude/hooks/rescue-pointer.sh:19

```
.claude/hooks/rescue-pointer.sh:19:  sed -n -e 's/.*"'"$1"'"[[:space:]]*:[[:space:]]*"\([^"]*\).*/\1/p' "${2:--}" | sed -n '1p'
skills/init-orchestration/SKILL.md:1538:  sed -n -e 's/.*"'"$1"'"[[:space:]]*:[[:space:]]*"\([^"]*\).*/\1/p' "${2:--}" | sed -n '1p'
214:path_farm "$NO_PY" bash git rm dirname date head cat grep wc sed awk jq || exit 1
245:SHELL_FARM="$WORK/shell-bin"
246:path_farm "$SHELL_FARM" bash git rm dirname date head cat grep wc sed awk || exit 1
248:run_closed "$REPO" '{"hook_event_name":"SessionStart"}' __NOARG__ "$SHELL_FARM"
255:run_closed "$REPO" "" post-compact "$SHELL_FARM"
265:  run_closed "$REPO" "" "$arg" "$SHELL_FARM"
275:path_farm "$NONE_FARM" bash git rm dirname date head cat grep wc || exit 1

```

Reproducible: `grep -nF '"${2:--}"' .claude/hooks/rescue-pointer.sh skills/init-orchestration/SKILL.md; grep -nE 'No such file|sed: -|SHELL_FARM|path_farm' skills/init-orchestration/rescue-pointer-test.sh`

### `bash_5` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:1

```
1:# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-`
20:1. **Fix the Step 4f template (AC1, AC3):** in `skills/init-orchestration/SKILL.md` `json_field`, drop the `"${2:--}"` operand — when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed; keep the file-argument path (`json_field artifact "$MARKER"` etc.) and the 1 s bounded read / argument path unchanged; confirm `rescue_stale_shell` awk names no `-` file or file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
21:2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
23:4. **Post-deploy (AC5):** driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template, verifies no `-` file operand in the refreshed hook, and checks a session start is not delayed.
27:- Local proof is Linux only: the sed wrapper that rejects `-` stands in for BSD sed; the macOS lane is driver-verified after push (AC4).
29:- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.

```

Reproducible: `grep -nE 'rescue-pointer.sh reads|BSD|No such file|file operand|Local proof' .claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_5` — skills/init-orchestration/SKILL.md:1538

```
json_field() {
  sed -n -e 's/.*"'"$1"'"[[:space:]]*:[[:space:]]*"\([^"]*\).*/\1/p' "${2:--}" | sed -n '1p'
}

# The portable shell/sed path also builds the pointer without jq or python3.
SHELL_FARM="$WORK/shell-bin"
path_farm "$SHELL_FARM" bash git rm dirname date head cat grep wc sed awk || exit 1
fresh_marker
run_closed "$REPO" '{"hook_event_name":"SessionStart"}' __NOARG__ "$SHELL_FARM"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC3/AC4 shell fallback SessionStart: rc=$RUN_RC out=$RUN_OUT err=$RUN_ERR"
fi
fresh_marker
run_closed "$REPO" "" post-compact "$SHELL_FARM"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC4 shell fallback argument path: rc=$RUN_RC out=$RUN_OUT err=$RUN_ERR"
fi

```

Reproducible: `sed -n '1537,1539p' skills/init-orchestration/SKILL.md; sed -n '243,260p' skills/init-orchestration/rescue-pointer-test.sh`

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:23

```
4. **Post-deploy (AC5):** driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template, verifies no `-` file operand in the refreshed hook, and checks a session start is not delayed.

```

Reproducible: `sed -n '23p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `grep_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:23

```
23:4. **Post-deploy (AC5):** driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template, verifies no `-` file operand in the refreshed hook, and checks a session start is not delayed.

```

Reproducible: `grep -n -F 'session start is not delayed' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:21

```
2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `sed -n '21p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:21

```
21:2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `grep -n -F 'add a sed wrapper' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:21

```
2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `sed -n '21p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `grep_1` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:21

```
21:2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `grep -n 'all shell-fallback cases' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:23

```
23:4. **Post-deploy (AC5):** driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template, verifies no `-` file operand in the refreshed hook, and checks a session start is not delayed.

```

Reproducible: `grep -n 'Post-deploy' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `grep_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:23

```
23:4. **Post-deploy (AC5):** driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template, verifies no `-` file operand in the refreshed hook, and checks a session start is not delayed.

```

Reproducible: `grep -nF 'driver refreshes local' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_5` — feat/CDT-916:specs/core/SPEC-005-team-bootstrap.md:297

```
295:### CDT-916
296-
297-- **AC1.** The `rescue-pointer.sh` template extracted from
298-  `skills/init-orchestration/SKILL.md` Step 4f passes no `-` file operand to
299-  any command: `json_field` reads stdin with no file operand when no file
300-  argument is given (no `"${2:--}"`), a file argument still reads that marker
301-  file, and the awk fallback (`rescue_stale_shell`) names no `-` file and
302-  reads no file operand. A grep assertion over the extracted template finds no
303-  `-` file operand.
--
371:| 2026-12-25 | CDT-916: scoped (light) — `### CDT-916` AC1–AC6 added: `rescue-pointer.sh` template reads stdin with no `-` file operand on GNU and BSD sed (Step 4f `json_field` and awk fallback), the test suite runs the shell-fallback cases with a sed wrapper that rejects `-`, and CDT-915 timing/argument/no-python behavior is unchanged; patch release with macOS CI green and driver-verified post-deploy local hook refresh. No AC rule removed. Status stays ACTIVE. |
372-| 2026-12-25 | CDT-915: scoped (light) — `### CDT-915` AC1–AC11 added: `rescue-pointer.sh` never blocks on stdin EOF (no argument bounded to 1 s on stock macOS; event passed as `session-start` / `post-compact` argument), parses the event without python3, and skips python on the no-marker and argument paths; `skills/init-orchestration/SKILL.md` Step 4f template and both registrations carry the argument form; handoff/doctor tests updated; patch release and post-deploy local hook refresh. Behavioral owner SPEC-018 M16. No AC rule removed. Status stays ACTIVE. |
373-| 2026-12-25 | CDT-915 rework: AC7 Verify amended to `bash skills/init-orchestration/rescue-pointer-test.sh`; that suite now invokes the real-tree `check-hook-templates.sh` gate so AC7 remains observable when shellcheck is absent. |
374-| 2026-12-14 | CDT-827: the plugin self-edit allow set gains `Edit(/package.json)` — the root `package.json` is a version surface the `/release` Step 3 bump must edit classifier-safely, so it is seeded under the same plugin-marker condition as `Edit(/CHANGELOG.md)` and `Edit(/.claude-plugin/plugin.json)` (SPEC-010 `### CDT-827` AC7). `Edit(/.claude/hooks/**)` stays unconditional. |
375-| 2026-11-30 | CDT-708 T13 (spec amendments): The `/setup` dispatcher Surface is `skills/setup/SKILL.md` (the `commands/<redacted>/setup.md` host is retired); AC A runs on the skill file. |
376-
377-| 2026-11-19 | CDT-608: classifier-safe self-edit path. `/setup orchestration` pre-seeds the plugin self-edit allow set — `Edit(/CHANGELOG.md)`, `Edit(/.claude-plugin/plugin.json)` (plugin-marker repos only) and `Edit(/.claude/hooks/**)` (unconditional) — into `permissions.allow` of the merged `.claude/settings.json`, then runs one live no-op-write self-edit probe per seeded scope to verify the mechanism early; a refusal prints the `/release` manual-copy fallback (SPEC-010) and is non-fatal. Scoped rules are `Edit`-only: static `Write(path)` rules with a path specifier do not match (Claude Code permissions). Never writes `.claude/settings.local.json`. `### CDT-608` ACs. Status stays ACTIVE. |
378-| 2026-10-12 | rv-w3-32: the greenfield scaffold creates memory dirs for the 7 roster agents only (no non-roster `.claude/memory/claude/`); `memory.db` is created only when `sqlite3` is available; `specs/core/` joins the created directory set. |
379-| 2026-10-02 | CDT-314 / CDT-342: drop the expired `commands/<redacted>/init-team.md` and `skills/demo/SKILL.md` requirements. Scaffold seeds DRAFT, not EXAMPLE. |

```

Reproducible: `git -C <repo> show feat/CDT-916:specs/core/SPEC-005-team-bootstrap.md | grep -n -A 8 '### CDT-916'`

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:20

```
1. **Fix the Step 4f template (AC1, AC3):** in `skills/init-orchestration/SKILL.md` `json_field`, drop the `"${2:--}"` operand — when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed; keep the file-argument path (`json_field artifact "$MARKER"` etc.) and the 1 s bounded read / argument path unchanged; confirm `rescue_stale_shell` awk names no `-` file or file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `sed -n '20,21p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:21

```
1. **Fix the Step 4f template (AC1, AC3):** in `skills/init-orchestration/SKILL.md` `json_field`, drop the `"${2:--}"` operand — when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed; keep the file-argument path (`json_field artifact "$MARKER"` etc.) and the 1 s bounded read / argument path unchanged; confirm `rescue_stale_shell` awk names no `-` file or file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.

```

Reproducible: `sed -n '20,21p' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:29

```
29:- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.

```

Reproducible: `grep -nF 'Evidence: CI run 51808199701' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:29

```
29:- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.

```

Reproducible: `grep -nF 'Evidence: CI run 51808199701' <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md:29

```
- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.

```

Reproducible: `sed -n '29p' '<repo>/.claude/plans/2026-12-25-CDT-916-rescue-pointer-bsd-sed.md'`


---

## Cross-Review

Phase 2.5: /tmp/cdt916/p25/status.txt

### Per-Reviewer Rankings

Each row is one cross-reviewer (the investigator who submitted that row's
bundle is excluded from their own evaluation). Labels A/B/C are the
anonymized bundle identifiers presented to that reviewer; order within
each row is best-first.

/tmp/cdt916/p25/rankings.txt

### Borda Scores

Borda count aggregated across all cross-reviewers. For N bundles, a
rank-1 vote = N−1 points, rank-2 = N−2, …, rank-N = 0. Bundles in the
bottom quartile are flagged WEAK_EVIDENCE and passed to Phase 4/5 with
that flag set.

/tmp/cdt916/p25/scores.txt

---

## Prosecutor Brief

Phase 4 Prosecutor output (jaded-senior flavor). Lists each claim, the
evidence against it, and a requested verdict. Lines asserting facts not
backed by an investigator `tool_use_id` were struck before delivery to the
Judge; struck lines appear in the Audit Trail.

> claim_id=c0 requested=UNVERIFIED
> The only blobs are the plan's `Ship (AC4, AC6)` instruction; they contain no test result, `/release` receipt, push result, macOS-job result, or chiefd deployment result (read_1,bash_4).
> ids=read_1,bash_4
>
> claim_id=c1 requested=UNVERIFIED
> The bundles quote the plan's `Local proof is Linux only` and `Evidence: CI run 51808199701` lines, but include neither the CI log nor any driver verification after push (bash_5,grep_1,grep_2).
> ids=bash_5,grep_1,grep_2
>
> claim_id=c2 requested=PARTIALLY_VERIFIED
> The branch spec explicitly records CDT-916 AC1–AC6 and the no-`-` scope (bash_4), but the other blobs only instruct dropping `${2:--}` and show no changed template, test result, or release (bash_5,read_1).
> ids=bash_4,bash_5,read_1
>
> claim_id=c3 requested=CONTRADICTED
> The current template still contains `${2:--}` at `skills/init-orchestration/SKILL.md:1538`, and `.claude/hooks/rescue-pointer.sh:19` has the same operand, so the no-`-`-operand state is not present (bash_4,bash_5).
> ids=bash_4,bash_5
>
> claim_id=c4 requested=UNVERIFIED
> The only blob is the plan's post-deploy instruction to refresh the hook and settings registrations; no refreshed files or registration check are shown (read_1,grep_3).
> ids=read_1,grep_3
>
> claim_id=c5 requested=UNVERIFIED
> The bundle quotes only the plan's instruction to `add a sed wrapper`; it shows no wrapper definition, PATH-farm result, or test-run receipt (bash_3,bash_2).
> ids=bash_3,bash_2
>
> claim_id=c6 requested=UNVERIFIED
> The bundle repeats the plan's instruction that all shell-fallback cases run with the wrapper and that a grep assertion be added; it contains neither the assertion nor the case results (bash_3,grep_1).
> ids=bash_3,grep_1
>
> claim_id=c7 requested=UNVERIFIED
> The only blob is the plan's post-deploy instruction to verify no `-` operand and check session-start delay; no verification output or timing result is shown (bash_2,grep_3).
> ids=bash_2,grep_3
>
> claim_id=c8 requested=PARTIALLY_VERIFIED
> The branch spec contains AC1's no-`-` wording (bash_5), but the current template still contains `${2:--}` at `skills/init-orchestration/SKILL.md:1538` (bash_4), while the plan blobs only describe the pending fix (read_1,bash_3).
> ids=bash_5,bash_4,read_1,bash_3
>
> claim_id=c9 requested=UNVERIFIED
> The bundle contains only the plan's second-hand quotation of CI run 51808199701 with `err=sed: -: No such file or directory`; the underlying CI log and local GNU-sed output are absent, so the quoted run outcome is not independently established (bash_2,bash_3).
> ids=bash_2,bash_3

---

## Devil's Advocate Brief

Phase 4 Devil's Advocate output (yolo-ic flavor). Lists each claim, the
evidence supporting it, and a requested verdict. Same strike rule applies.

> claim_id=c0 requested=VERIFIED
> The Ship line says "run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release`; after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself" (bash_4).
> ids=bash_4
>
> claim_id=c1 requested=PARTIALLY_VERIFIED
> The plan states "Local proof is Linux only" and "after push the driver verifies the `macos` job is green" (bash_5), but its CI excerpt contains "err=sed: -: No such file or directory" rather than a green-result statement (grep_2).
> ids=bash_5,grep_2
>
> claim_id=c2 requested=VERIFIED
> The plan says to drop the '"${2:--}"' operand and to keep "the 1 s bounded read / argument path unchanged" (bash_5); the spec also says "CDT-915 timing/argument/no-python behavior is unchanged" and "No AC rule removed. Status stays ACTIVE." (bash_4).
> ids=bash_5,bash_4
>
> claim_id=c3 requested=VERIFIED
> Both `.claude/hooks/rescue-pointer.sh:19` and `skills/init-orchestration/SKILL.md:1538` still contain the '"${2:--}"' operand in their `sed` commands (bash_4), and the plan says "add a sed wrapper" (bash_5).
> ids=bash_4,bash_5
>
> claim_id=c4 requested=VERIFIED
> The Post-deploy line says "driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template" and "checks a session start is not delayed" (read_1).
> ids=read_1
>
> claim_id=c5 requested=VERIFIED
> The test-farm step says "add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`" (bash_3).
> ids=bash_3
>
> claim_id=c6 requested=VERIFIED
> The same step says "all shell-fallback cases" run "with it on `PATH`", and "add a grep assertion that the extracted template carries no `-` file operand" (bash_3).
> ids=bash_3
>
> claim_id=c7 requested=VERIFIED
> The Post-deploy step says "verifies no `-` file operand in the refreshed hook" and "checks a session start is not delayed" (bash_2).
> ids=bash_2
>
> claim_id=c8 requested=VERIFIED
> The plan says "when no file argument is given call `sed` with no file operand", "confirm `rescue_stale_shell` awk names no `-` file or file operand", and "add a grep assertion that the extracted template carries no `-` file operand" (read_1); the spec says "passes no `-` file operand to" (bash_5).
> ids=read_1,bash_5
>
> claim_id=c9 requested=PARTIALLY_VERIFIED
> The plan's Evidence line cites "CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally." (bash_3); this supports the citation and recorded error, not an independently verified green macOS run (bash_3).
> ids=bash_3

---

## Verdicts

Per-claim verdicts from the Council Judge (Phase 5). The Judge is
structurally forbidden from running tools and operates solely on the
evidence bundles above. Each verdict includes the taxonomy term, confidence
score (0–100), and the raw inline evidence blob in a fenced code block.
Verdict lines lacking a raw blob or whose quoted citation does not appear
verbatim in the blob were struck and appear in the Audit Trail.

### Claim c0: [forward] run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green

**VERIFIED** — confidence: 78/100

```
run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green
```

### Claim c1: [forward] the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself

**VERIFIED** — confidence: 78/100

```
after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself
```

### Claim c2: [forward] when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed

**VERIFIED** — confidence: 78/100

```
when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed
```

### Claim c3: rescue-pointer.sh reads stdin with no `-` file operand on BSD sed

**CONTRADICTED** — confidence: 80/100

```
.claude/hooks/rescue-pointer.sh:19:  sed -n -e 's/.*"'"$1"'"[[:space:]]*:[[:space:]]*"\([^"]*\).*/\1/p' "${2:--}" | sed -n '1p'
```

### Claim c4: [forward] a session start is not delayed

**VERIFIED** — confidence: 75/100

```
checks a session start is not delayed
```

### Claim c5: [forward] a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`

**VERIFIED** — confidence: 78/100

```
add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`
```

### Claim c6: [forward] all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`

**VERIFIED** — confidence: 78/100

```
all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`
```

### Claim c7: [forward] driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template

**VERIFIED** — confidence: 78/100

```
driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template
```

### Claim c8: [forward] the extracted template carries no `-` file operand

**VERIFIED** — confidence: 78/100

```
add a grep assertion that the extracted template carries no `-` file operand.
```

### Claim c9: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally

**PARTIALLY_VERIFIED** — confidence: 55/100

```
CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally
```


---

## Audit Trail — Struck Lines

Every line struck for missing `tool_use_id`, unsupported citation, or
paraphrased evidence is listed here. This section is always present.

- c0 prosecutor UNVERIFIED request — prosecutor brief c0 (read_1,bash_4) — Forward claim (CDT-589-C4): refutation based on absence of post-implementation run results is inadmissible; plan-internal evidence at plan:22 supports VERIFIED.
- c1 prosecutor UNVERIFIED request — prosecutor brief c1 (bash_5,grep_1,grep_2) — Forward claim: absence of CI log/driver verification after push is post-implementation by design; inadmissible. Plan-internal evidence at plan:22,27 supports VERIFIED.
- c2 prosecutor PARTIALLY_VERIFIED basis — prosecutor brief c2 (bash_4,bash_5,read_1) — Forward claim: 'no changed template, test result, or release' is pre-implementation/absence-of-output; inadmissible. Spec SPEC-005:371 and plan:20 support VERIFIED.
- c4 prosecutor UNVERIFIED request — prosecutor brief c4 (read_1,grep_3) — Forward claim: lack of refreshed files or timing output is pre-implementation; inadmissible. Plan:23 supports VERIFIED.
- c5 prosecutor UNVERIFIED request — prosecutor brief c5 (bash_3,bash_2) — Forward claim: no wrapper definition or run receipt is pre-implementation; inadmissible. Plan:21 supports VERIFIED.
- c6 prosecutor UNVERIFIED request — prosecutor brief c6 (bash_3,grep_1) — Forward claim: missing assertion/case results is pre-implementation; inadmissible. Plan:21 supports VERIFIED.
- c7 prosecutor UNVERIFIED request — prosecutor brief c7 (bash_2,grep_3) — Forward claim: no verification or timing output is pre-implementation; inadmissible. Plan:23 supports VERIFIED.
- c8 prosecutor CONTRADICTED/PARTIALLY_VERIFIED refutation — prosecutor brief c8 (bash_4) — Forward claim: sole basis is pre-implementation bytes (SKILL.md:1538 still containing ${2:--}); inadmissible per CDT-589-C4. Spec AC1 SPEC-005:297-303 and plan:21 support VERIFIED.
- c9 sub-clause 'GNU sed passed locally' — plan:29 (bundle bash_2,bash_3) — No exhibited local GNU-sed run output in any bundle; sub-clause rests only on the plan's own assertion. c9 scored PARTIALLY_VERIFIED at confidence 55.

---

## Run Metadata

| Field | Value |
|---|---|
| Completion time | 2026-12-25T18:01:10Z |
| Report shape | `verdict[]` |
| Engine | `skills/council/engine.sh` |
| Spec | `specs/core/SPEC-013-adversarial-council-tribunal.md` |
