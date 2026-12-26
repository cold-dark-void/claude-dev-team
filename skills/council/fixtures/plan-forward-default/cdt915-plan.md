# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument

Spec: `specs/core/SPEC-005-team-bootstrap.md` → `### CDT-915` (committed on `feat/CDT-915`). Light tier, one implementer. Behavioral owner SPEC-018 M16/M13.

## Tracking
- source: linear
- ticket_id: CDT-915
- closes:
  - linear:CDT-915
- autopilot_on: true
- autopilot_bump: patch

## Ticket class
ticket_class: auth-secrets

## Process ACs
process_acs: AC10, AC11

## Plan
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
- `skills/init-orchestration/rescue-pointer-test.sh` (new `*-test.sh` suite): extract the Step 4f template verbatim (like `escalation-gate-test.sh`); held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line; marker consumed on `session-start` and kept on `post-compact`/unknown arg; legacy closed-stdin `SessionStart`/`PostCompact` event parse and timed-out unknown; python3-absent + jq argument path; no-marker fast exit; stale/missing-artifact paths; static registration assertion; PATH farm with no `timeout`/`gtimeout`.
- `skills/handoff/precompact-test.sh`: T11b–T11d live-hook cases call `rescue-pointer.sh post-compact` / `session-start` with the argument form; keep T12 pointer-only assertions unchanged.
- `skills/doctor/test.sh`: update the `write_full_hooks_settings` `PostCompact` / `SessionStart` rescue-pointer fixture commands to the argument form (the only pinned old text); doctor `hooks.events` / `hooks.hygiene` logic unchanged.
- Verify and ship: `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/init-orchestration/check-hook-templates.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release` (AC11); post-deploy driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations and checks a post-compaction session start (AC10).

## Scope notes
- Spec home: `specs/core/SPEC-005-team-bootstrap.md` `### CDT-915` AC1–AC11; AC10 and AC11 are `[process]`; `## Scope notes` records the held-open-stdin definition, macOS portability (no GNU `timeout`), and out-of-scope startup delays.
- Resolved scope question: "skip python entirely on the argument path" is made observable as "with python3 absent and jq present the argument path and legacy event parse still work"; no opinion on the marker-line parser when neither jq nor python3 is present beyond fail-open exit 0.
- Out of scope: other startup delays in the same session (Linear MCP init, first-token latency), PreCompact capture and marker schema, `/handoff`, SPEC-018 M12/M14/M15/M17/M18, and any new user-invocable Surface.
- Evidence: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked.

## Copy-extract

COPY-ACCEPTED: divergence-expected
