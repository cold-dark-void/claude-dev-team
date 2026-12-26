# CDT-916 — rescue-pointer.sh reads stdin with no `-` file operand on BSD sed; test farm rejects `-`

Spec: `specs/core/SPEC-005-team-bootstrap.md` → `### CDT-916` (committed on `feat/CDT-916`). Light tier, one implementer. Behavioral owner SPEC-018 M16 (unchanged).

## Tracking
- source: linear
- ticket_id: CDT-916
- closes:
  - linear:CDT-916
- autopilot_on: true
- autopilot_bump: patch

## Ticket class
ticket_class: auth-secrets

## Process ACs
process_acs: AC4, AC5, AC6

## Plan
1. **Fix the Step 4f template (AC1, AC3):** in `skills/init-orchestration/SKILL.md` `json_field`, drop the `"${2:--}"` operand — when no file argument is given call `sed` with no file operand so stdin is read on GNU and BSD sed; keep the file-argument path (`json_field artifact "$MARKER"` etc.) and the 1 s bounded read / argument path unchanged; confirm `rescue_stale_shell` awk names no `-` file or file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
2. **Harden the test farm (AC1, AC2):** in `skills/init-orchestration/rescue-pointer-test.sh`, add a sed wrapper in the shell-fallback PATH farm that exits non-zero with `sed: -: No such file or directory` when any argument is `-`; all shell-fallback cases (`SessionStart` consumes, `PostCompact` keeps, argument path prints, stale marker deleted) run with it on `PATH`; add a grep assertion that the extracted template carries no `-` file operand. Verify: `bash skills/init-orchestration/rescue-pointer-test.sh`.
3. **Ship (AC4, AC6):** run `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release`; after push the driver verifies the `macos` job is green and chiefd's post-release watch deploys chiefd and the plugin itself; `caseP21` is a flake to confirm (runner test untouched unless it reproduces locally); decision cards follow the operator answers.
4. **Post-deploy (AC5):** driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations from the new template, verifies no `-` file operand in the refreshed hook, and checks a session start is not delayed.

## Scope notes
- Spec home: `specs/core/SPEC-005-team-bootstrap.md` `### CDT-916` AC1–AC6; AC4, AC5, AC6 are `[process]`. Only copy of the hook body is the Step 4f template; handoff/doctor tests read the live hook or registration text and need no edit.
- Local proof is Linux only: the sed wrapper that rejects `-` stands in for BSD sed; the macOS lane is driver-verified after push (AC4).
- Files to touch: `skills/init-orchestration/SKILL.md`, `skills/init-orchestration/rescue-pointer-test.sh`.
- Evidence: CI run 51808199701 job `macos` — `AC3/AC4 shell fallback SessionStart: rc=0 ... err=sed: -: No such file or directory`; GNU sed passed locally.
