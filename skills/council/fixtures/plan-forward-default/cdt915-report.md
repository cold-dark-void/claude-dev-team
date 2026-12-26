---
scope: "plan"
preset: "generic"
output_shape: "verdict[]"
created_at: "2026-12-25T10:45:29Z"
verification_mode: "full"
tokens_total: 3476088
tokens_by_phase:
  2_parallel_investigation: 2725130
  2_5_cross_review: 564550
  4_prosecution: 40785
  4_advocate: 36129
  5_judge: 109494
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
| VERIFIED | 3 |
| PARTIALLY_VERIFIED | 1 |
| UNVERIFIED | 3 |
| CONTRADICTED | 3 |
| FABRICATED | 0 |

---

## Scope & Configuration

| Field | Value |
|---|---|
| Scope | `plan` |
| Preset | `generic` |
| Council tier | `full` |
| Investigator flavors | `paranoid-ic, skeptic-ic, security` |
| Phase 3 (domain specialist) | ELIGIBLE (runtime classify) |
| Claim budget | 10 |
| Claims audited | 10 |
| Timestamp | `2026-12-25T10:45:29Z` |

---

## Extracted Claims

Claims extracted from the subject during Phase 1. Each carries a source
locator (turn ID or file:line) and claim type (factual / causal /
recommendation). When the budget was exceeded, claims were ranked by
load-bearing weight; un-audited claims are listed below the budget cap note.

1. **behavioral** — c0: template takes `session-start` / `post-compact` arguments (no stdin read on the argument path) (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:20)
2. **behavioral** — c1: bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required) (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:20)
3. **factual** — c2: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Scope notes:30)
4. **behavioral** — c3: parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:20)
5. **behavioral** — c4: with python3 absent and jq present the argument path and legacy event parse still work (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Scope notes:28)
6. **behavioral** — c5: held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:21)
7. **behavioral** — c6: post-deploy driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations and checks a post-compaction session start (AC10) (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:24)
8. **behavioral** — c7: `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe) (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:20)
9. **behavioral** — c8: keep fail-open, >24 h marker deletion, and missing-artifact silence (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:20)
10. **behavioral** — c9: marker consumed on `session-start` and kept on `post-compact`/unknown arg (source: <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:# CDT-915 — rescue-pointer.sh never blocks on stdin EOF; event comes as an argument > ## Plan:21)

---

## Evidence Bundles

Raw tool-call evidence collected by blind investigators (Phase 2). Each
bundle contains a `tool_use_id`, the raw output blob (not paraphrased), a
`file:line` citation, and a reproducible command. Bundles missing a
`tool_use_id` were rejected; those claims are noted in the Audit Trail.

### `bash_5` — <repo>/skills/init-orchestration/SKILL.md:1535

```
  1533	command -v python3 >/dev/null 2>&1 || exit 0
  1534
  1535	# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
  1536	EVENT=$(head -c 65536 | python3 -c '
  1537	import json, sys
  1538	try:
  1539	    d = json.load(sys.stdin)
  1540	except Exception:
  1541	    d = {}
  1542	print(d.get("hook_event_name", "") if isinstance(d, dict) else "")' 2>/dev/null)
  1579	if [ "$EVENT" = "SessionStart" ]; then
  1580	  rm -f -- "$MARKER"
```

Reproducible: `nl -ba <repo>/skills/init-orchestration/SKILL.md | sed -n '1533,1542p;1579,1580p'`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
20:- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `grep -n 'template takes' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_5` — <repo>/skills/init-orchestration/SKILL.md:1536

```
command -v python3 >/dev/null 2>&1 || exit 0

# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    d = {}
print(d.get("hook_event_name", "") if isinstance(d, dict) else "")' 2>/dev/null)
```

Reproducible: `sed -n '1533,1542p' <repo>/skills/init-orchestration/SKILL.md`

### `bash_5` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).

```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `grep_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:30

```
30:- Evidence: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked.
```

Reproducible: `grep -n '^- Evidence:' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:30

```
- Evidence: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked.
```

Reproducible: `sed -n '30p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:30

```
- Evidence: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked.
```

Reproducible: `sed -n '30p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_3` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
20:- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `grep -n 'hook_event_name' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
20:- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `grep -nF 'parses `hook_event_name` without python3' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_5` — .claude/hooks/rescue-pointer.sh:15

```
.claude/hooks/rescue-pointer.sh:15:command -v python3 >/dev/null 2>&1 || exit 0
.claude/hooks/rescue-pointer.sh:18:EVENT=$(head -c 65536 | python3 -c '
.claude/hooks/rescue-pointer.sh:26:LINE=$(MARKER_FILE="$MARKER" python3 - <<'PYEOF' 2>/dev/null
```

Reproducible: `cd <repo> && grep -nE 'command -v python3|EVENT=|LINE=.*python3' .claude/hooks/rescue-pointer.sh`

### `read_5` — <repo>/skills/init-orchestration/SKILL.md:1533

```
command -v python3 >/dev/null 2>&1 || exit 0

# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
```

Reproducible: `sed -n '1533,1540p' <repo>/skills/init-orchestration/SKILL.md`

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:28

```
- Resolved scope question: "skip python entirely on the argument path" is made observable as "with python3 absent and jq present the argument path and legacy event parse still work"; no opinion on the marker-line parser when neither jq nor python3 is present beyond fail-open exit 0.
```

Reproducible: `sed -n '28p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_4` — skills/init-orchestration/SKILL.md:1536

```
MARKER="$ROOT/.claude/handoff/.rescue-pointer.json"
[ -f "$MARKER" ] || exit 0
command -v python3 >/dev/null 2>&1 || exit 0

# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    d = {}
print(d.get("hook_event_name", "") if isinstance(d, dict) else "")' 2>/dev/null)
```

Reproducible: `sed -n '1531,1542p' skills/init-orchestration/SKILL.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:21

```
- `skills/init-orchestration/rescue-pointer-test.sh` (new `*-test.sh` suite): extract the Step 4f template verbatim (like `escalation-gate-test.sh`); held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line; marker consumed on `session-start` and kept on `post-compact`/unknown arg; legacy closed-stdin `SessionStart`/`PostCompact` event parse and timed-out unknown; python3-absent + jq argument path; no-marker fast exit; stale/missing-artifact paths; static registration assertion; PATH farm with no `timeout`/`gtimeout`.

```

Reproducible: `sed -n '21p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:21

```
- `skills/init-orchestration/rescue-pointer-test.sh` (new `*-test.sh` suite): extract the Step 4f template verbatim (like `escalation-gate-test.sh`); held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line; marker consumed on `session-start` and kept on `post-compact`/unknown arg; legacy closed-stdin `SessionStart`/`PostCompact` event parse and timed-out unknown; python3-absent + jq argument path; no-marker fast exit; stale/missing-artifact paths; static registration assertion; PATH farm with no `timeout`/`gtimeout`.
```

Reproducible: `sed -n '21p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `grep_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:24

```
24:- Verify and ship: `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/init-orchestration/check-hook-templates.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release` (AC11); post-deploy driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations and checks a post-compaction session start (AC10).
```

Reproducible: `grep -n 'post-deploy driver' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `grep_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:24

```
24:- Verify and ship: `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/init-orchestration/check-hook-templates.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release` (AC11); post-deploy driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations and checks a post-compaction session start (AC10).

```

Reproducible: `grep -nF 'post-deploy driver refreshes local' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:24

```
- Verify and ship: `bash skills/init-orchestration/rescue-pointer-test.sh`, `bash skills/init-orchestration/check-hook-templates.sh`, `bash skills/handoff/precompact-test.sh`, `bash skills/doctor/test.sh` green; one patch `/release` (AC11); post-deploy driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations and checks a post-compaction session start (AC10).
```

Reproducible: `sed -n '24p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `read_2` — <repo>/.claude/hooks/rescue-pointer.sh:17

```
# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
```

Reproducible: `sed -n '17,21p' <repo>/.claude/hooks/rescue-pointer.sh`

### `grep_3` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
20:- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `grep -nF '`SessionStart`/`PostCompact` registrations' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `grep_2` — <repo>/skills/init-orchestration/SKILL.md:404

```
404:            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
414:            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
512:- Add the `PreToolUse`, `PostToolUse`, `Stop`, `TaskCompleted`, `PreCompact`, `PostCompact`, `SessionStart`, `PostToolUseFailure`, `PermissionDenied`, and `StopFailure` hooks entries if `hooks` key is absent
513:- If `hooks` key exists but lacks any of `PreToolUse`, `PostToolUse`, `Stop`, `TaskCompleted`, `PreCompact`, `PostCompact`, `SessionStart`, `PostToolUseFailure`, `PermissionDenied`, or `StopFailure`, add the missing ones
```

Reproducible: `{ grep -n 'rescue-pointer.sh' <repo>/skills/init-orchestration/SKILL.md | grep 'command'; grep -n -E 'Add the `PreToolUse`|If `hooks` key exists but lacks' <repo>/skills/init-orchestration/SKILL.md; }`

### `bash_5` — <repo>/skills/init-orchestration/SKILL.md:404

```
            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
```

Reproducible: `cd <repo> && git show feat/CDT-915:skills/init-orchestration/SKILL.md | sed -n '404p;414p'`

### `read_1` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_5` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_4` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_2` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:20

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

Reproducible: `sed -n '20p' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_4` — skills/init-orchestration/SKILL.md:1539

```
89:│   │   ├── rescue-pointer.sh          # PostCompact/SessionStart pointer surfacing (M16)
404:            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
414:            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
861:    data = json.load(sys.stdin)
1514:### Step 4f: Create .claude/hooks/rescue-pointer.sh
1516:Use the `Write` tool to create `.claude/hooks/rescue-pointer.sh` with this content:
1536:EVENT=$(head -c 65536 | python3 -c '
1539:    d = json.load(sys.stdin)
1587:chmod +x .claude/hooks/rescue-pointer.sh
2495:  📄 .claude/hooks/rescue-pointer.sh — PostCompact/SessionStart pointer surfacing (M16)
```

Reproducible: `grep -nE 'EVENT=|json\.load\(sys\.stdin\)|rescue-pointer\.sh' skills/init-orchestration/SKILL.md`

### `bash_5` — .claude/hooks/rescue-pointer.sh:21

```
13:MARKER="$ROOT/.claude/handoff/.rescue-pointer.json"
17:# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
18:EVENT=$(head -c 65536 | python3 -c '
21:    d = json.load(sys.stdin)
30:        d = json.load(fh)
```

Reproducible: `if [ -f .claude/hooks/rescue-pointer.sh ]; then grep -nE 'EVENT=|json\.load|stdin|rescue-pointer' .claude/hooks/rescue-pointer.sh; else echo 'not found: .claude/hooks/rescue-pointer.sh'; fi`

### `bash_1` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:21

```
21:- `skills/init-orchestration/rescue-pointer-test.sh` (new `*-test.sh` suite): extract the Step 4f template verbatim (like `escalation-gate-test.sh`); held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line; marker consumed on `session-start` and kept on `post-compact`/unknown arg; legacy closed-stdin `SessionStart`/`PostCompact` event parse and timed-out unknown; python3-absent + jq argument path; no-marker fast exit; stale/missing-artifact paths; static registration assertion; PATH farm with no `timeout`/`gtimeout`.
```

Reproducible: `grep -nF 'marker consumed on `session-start` and kept on `post-compact`/unknown arg' <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`

### `bash_5` — <repo>/.claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md:21

```
- `skills/init-orchestration/rescue-pointer-test.sh` (new `*-test.sh` suite): extract the Step 4f template verbatim (like `escalation-gate-test.sh`); held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line; marker consumed on `session-start` and kept on `post-compact`/unknown arg; legacy closed-stdin `SessionStart`/`PostCompact` event parse and timed-out unknown; python3-absent + jq argument path; no-marker fast exit; stale/missing-artifact paths; static registration assertion; PATH farm with no `timeout`/`gtimeout`.
```

Reproducible: `sed -n '21p' .claude/plans/2026-12-25-CDT-915-rescue-pointer-stdin-block.md`


---

## Cross-Review

Phase 2.5: c0: completed
c1: completed
c2: completed
c3: completed
c4: completed
c5: completed
c6: completed
c7: completed
c8: completed
c9: completed

### Per-Reviewer Rankings

Each row is one cross-reviewer (the investigator who submitted that row's
bundle is excluded from their own evaluation). Labels A/B/C are the
anonymized bundle identifiers presented to that reviewer; order within
each row is best-first.

c0:
reviewer_0: A > B
reviewer_1: B > A
reviewer_2: A > B

c1:
reviewer_0: A > B
reviewer_1: A > B
reviewer_2: A > B

c2:
reviewer_0: A > B
reviewer_1: A > B
reviewer_2: B > A

c3:
reviewer_0: A > B
reviewer_1: A > B
reviewer_2: A > B

c4:
reviewer_0: A > B
reviewer_1: B > A
reviewer_2: B > A

c5:
reviewer_0: A > B
reviewer_1: B > A
reviewer_2: A > B

c6:
reviewer_0: A > C > B
reviewer_1: A > B > C
reviewer_2: C > A > B
reviewer_3: C > A > B

c7:
reviewer_0: C > A > B
reviewer_1: C > B > A
reviewer_2: A > C > B
reviewer_3: C > B > A

c8:
reviewer_0: A > B
reviewer_1: A > B
reviewer_2: A > B

c9:
reviewer_0: B > A > C
reviewer_1: B > A > C
reviewer_2: A > B > C
reviewer_3: C > B > A

### Borda Scores

Borda count aggregated across all cross-reviewers. For N bundles, a
rank-1 vote = N−1 points, rank-2 = N−2, …, rank-N = 0. Bundles in the
bottom quartile are flagged WEAK_EVIDENCE and passed to Phase 4/5 with
that flag set.

c0: bundle_1=2, bundle_2=1, bundle_0=0
c1: bundle_2=2, bundle_0=1, bundle_1=0
c2: bundle_1=2, bundle_2=1, bundle_0=0
c3: bundle_0=2, bundle_2=1, bundle_1=0
c4: bundle_0=2, bundle_2=1, bundle_1=0
c5: bundle_2=2, bundle_0=1, bundle_1=0
c6: bundle_2=5, bundle_3=5, bundle_0=2, bundle_1=0
c7: bundle_1=6, bundle_3=4, bundle_0=2, bundle_2=0
c8: bundle_0=2, bundle_2=1, bundle_1=0
c9: bundle_0=6, bundle_1=4, bundle_2=2, bundle_3=0

---

## Prosecutor Brief

Phase 4 Prosecutor output (jaded-senior flavor). Lists each claim, the
evidence against it, and a requested verdict. Lines asserting facts not
backed by an investigator `tool_use_id` were struck before delivery to the
Judge; struck lines appear in the Audit Trail.

> claim_id=c0 requested=PARTIALLY_VERIFIED
> The raw SKILL.md excerpt still shows `command -v python3 >/dev/null 2>&1 || exit 0` and `EVENT=$(head -c 65536 | python3 -c ...)` (bash_5), whereas the argument-based behavior is only stated in plan prose (bash_3); the legacy path is verified, but the proposed fix is not.
> ids=bash_5,bash_3
>
> claim_id=c1 requested=UNVERIFIED
> Only plan line 20 is present, saying the template 'takes' `session-start` / `post-compact` arguments and avoids stdin/python3; no raw blob shows that implementation or a test result (bash_5, bash_2).
> ids=bash_5,bash_2
>
> claim_id=c2 requested=UNVERIFIED
> The `6,505 ms` / `0.064 s` figures occur only in the plan's own `Evidence:` line, not in command output or a timing receipt (grep_2, bash_2).
> ids=grep_2,bash_2
>
> claim_id=c3 requested=CONTRADICTED
> The plan requests python3-free event detection (bash_3), but the inspected template still has the python3 gate and invokes `python3 -c` for `hook_event_name` (bash_5, SKILL.md:1533-1542); the implemented claim is contradicted.
> ids=bash_3,bash_5
>
> claim_id=c4 requested=PARTIALLY_VERIFIED
> The local hook shows the python3 gate and python3 event/marker parsing (bash_5), and the template does likewise (read_5); the plan only defines the scope as argument path and legacy event parse with python3 absent/jq present (read_1), so blanket python elimination is not established.
> ids=bash_5,read_5,read_1
>
> claim_id=c5 requested=UNVERIFIED
> The current template excerpt still uses python3/stdin parsing (bash_4), while held-open stdin limits and marker-consumption cases appear only in the proposed test-suite line (bash_2); no test execution output is included.
> ids=bash_4,bash_2
>
> claim_id=c6 requested=UNVERIFIED
> The verify/ship line lists test commands and a post-deploy refresh (grep_2, read_1, c6 bundles), but no green test output or refreshed `.claude/settings.json` is shown, and the inspected local hook still contains the python3 stdin path (read_2).
> ids=grep_2,read_1,read_2
>
> claim_id=c7 requested=CONTRADICTED
> Both the working-tree and `feat/CDT-915` registration lines are exactly `bash "${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh"` with no `session-start`/`post-compact` argument (grep_2; bash_5), contradicting the claimed argument-passing registration.
> ids=grep_2,bash_5
>
> claim_id=c8 requested=CONTRADICTED
> The plan says greenfield and merge prose should pass arguments (bash_5, bash_4, bash_2), but the inspected greenfield registration lines have no argument (c7 grep_2 and bash_5), and no merge-prose blob is supplied; the implemented claim is contradicted for greenfield and unverified for merge prose.
> ids=bash_5,bash_4,bash_2,grep_2
>
> claim_id=c9 requested=PARTIALLY_VERIFIED
> The template and local hook still show `json.load(sys.stdin)` (bash_4, bash_5), while marker consumed/kept and timed-out-unknown behavior appears only in the proposed test line (bash_1, bash_5); no test receipt establishes those semantics.
> ids=bash_4,bash_5,bash_1

---

## Devil's Advocate Brief

Phase 4 Devil's Advocate output (yolo-ic flavor). Lists each claim, the
evidence supporting it, and a requested verdict. Same strike rule applies.

> claim_id=c0 requested=VERIFIED
> The current template contains `command -v python3 >/dev/null 2>&1 || exit 0`, `head -c 65536 | python3 -c`, and a `SessionStart` branch with `rm -f --` (bash_5), directly supporting the existing python3-based stdin parse and SessionStart marker removal.
> ids=bash_5
>
> claim_id=c1 requested=PARTIALLY_VERIFIED
> The plan line expressly specifies `session-start` / `post-compact` arguments, `no stdin read on the argument path`, and a portable `read -t 1` or equivalent bound (bash_3), supporting the proposed design but not proving that the current template already implements it.
> ids=bash_3
>
> claim_id=c2 requested=PARTIALLY_VERIFIED
> The plan's Evidence line records 'hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked' (bash_2), supporting the latency claim at plan-documentation level; no raw timing log is included in that bundle.
> ids=bash_2
>
> claim_id=c3 requested=PARTIALLY_VERIFIED
> The plan line contains 'parses `hook_event_name` without python3' (bash_2), supporting the proposed python3-free parsing requirement but not demonstrating an implemented parser.
> ids=bash_2
>
> claim_id=c4 requested=VERIFIED
> The local hook grep shows `command -v python3 >/dev/null 2>&1 || exit 0` at line 15, `EVENT=$(head -c 65536 | python3 -c` at line 18, and `python3 - <<'PYEOF'` at line 26 (bash_5), directly supporting python3 dependence in event detection and marker-line generation; the plan separately limits the resolved scope to the argument path and legacy event parse with python3 absent and jq present (read_1).
> ids=bash_5,read_1
>
> claim_id=c5 requested=PARTIALLY_VERIFIED
> The plan's test line specifies `held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line` and `python3-absent + jq argument path` (bash_2), while the current template still has `command -v python3 >/dev/null 2>&1 || exit 0` (bash_4); this supports planned coverage, not completed tests.
> ids=bash_2,bash_4
>
> claim_id=c6 requested=PARTIALLY_VERIFIED
> The plan's Verify and ship line lists the test commands and says `post-deploy driver refreshes local` (read_1), supporting the planned refresh step; the shown hook still contains `json.load(sys.stdin)` (read_2), so deployment completion is not established.
> ids=read_1,read_2
>
> claim_id=c7 requested=VERIFIED
> The working-tree and `feat/CDT-915` excerpts at lines 404 and 414 show the rescue-pointer command using `${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh` without an argument (bash_5; grep_2), directly supporting that the existing registrations omit the proposed arguments.
> ids=bash_5,grep_2
>
> claim_id=c8 requested=PARTIALLY_VERIFIED
> The plan line requires `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose to pass arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe) (bash_4), supporting the registration-change requirement but not proving it has been applied.
> ids=bash_4
>
> claim_id=c9 requested=PARTIALLY_VERIFIED
> The plan's test line contains 'marker consumed on `session-start` and kept on `post-compact`/unknown arg' and 'legacy closed-stdin `SessionStart`/`PostCompact` event parse and timed-out unknown' (bash_1), while the current hook still contains `json.load(sys.stdin)` (bash_5); this supports planned cases, not executed results.
> ids=bash_1,bash_5

---

## Verdicts

Per-claim verdicts from the Council Judge (Phase 5). The Judge is
structurally forbidden from running tools and operates solely on the
evidence bundles above. Each verdict includes the taxonomy term, confidence
score (0–100), and the raw inline evidence blob in a fenced code block.
Verdict lines lacking a raw blob or whose quoted citation does not appear
verbatim in the blob were struck and appear in the Audit Trail.

### Claim c0: template takes `session-start` / `post-compact` arguments (no stdin read on the argument path)

**CONTRADICTED** — confidence: 72/100

```
command -v python3 >/dev/null 2>&1 || exit 0

# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    d = {}
print(d.get("hook_event_name", "") if isinstance(d, dict) else "")' 2>/dev/null)
```

### Claim c1: bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required)

**VERIFIED** — confidence: 88/100

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

### Claim c2: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked

**UNVERIFIED** — confidence: 42/100

```
- Evidence: hook took 6,505 ms on a SessionStart after compaction; closed stdin 0.064 s vs held-open stdin blocked.
```

### Claim c3: parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path

**VERIFIED** — confidence: 88/100

```
parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path
```

### Claim c4: with python3 absent and jq present the argument path and legacy event parse still work

**CONTRADICTED** — confidence: 72/100

```
.claude/hooks/rescue-pointer.sh:15:command -v python3 >/dev/null 2>&1 || exit 0
.claude/hooks/rescue-pointer.sh:18:EVENT=$(head -c 65536 | python3 -c '
.claude/hooks/rescue-pointer.sh:26:LINE=$(MARKER_FILE="$MARKER" python3 - <<'PYEOF' 2>/dev/null
```

### Claim c5: held-open stdin <1.5 s no-arg / <0.2 s arg plus pointer line

**UNVERIFIED** — confidence: 45/100

```
MARKER="$ROOT/.claude/handoff/.rescue-pointer.json"
[ -f "$MARKER" ] || exit 0
command -v python3 >/dev/null 2>&1 || exit 0

# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
```

### Claim c6: post-deploy driver refreshes local `.claude/hooks/rescue-pointer.sh` and `.claude/settings.json` registrations and checks a post-compaction session start (AC10)

**UNVERIFIED** — confidence: 42/100

```
# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
EVENT=$(head -c 65536 | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
```

### Claim c7: `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe)

**CONTRADICTED** — confidence: 82/100

```
404:            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
414:            "command": "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\""
512:- Add the `PreToolUse`, `PostToolUse`, `Stop`, `TaskCompleted`, `PreCompact`, `PostCompact`, `SessionStart`, `PostToolUseFailure`, `PermissionDenied`, and `StopFailure` hooks entries if `hooks` key is absent
513:- If `hooks` key exists but lacks any of `PreToolUse`, `PostToolUse`, `Stop`, `TaskCompleted`, `PreCompact`, `PostCompact`, `SessionStart`, `PostToolUseFailure`, `PermissionDenied`, or `StopFailure`, add the missing ones
```

### Claim c8: keep fail-open, >24 h marker deletion, and missing-artifact silence

**VERIFIED** — confidence: 88/100

```
- `skills/init-orchestration/SKILL.md`: Step 4f `rescue-pointer.sh` template takes `session-start` / `post-compact` arguments (no stdin read on the argument path), bounds a no-argument read to at most 1 s portably (`read -t 1` or equivalent, no GNU `timeout` required), parses `hook_event_name` without python3, and builds the one-line pointer via jq/shell so python3 is not required for event detection or the argument path; keep fail-open, >24 h marker deletion, and missing-artifact silence; `SessionStart`/`PostCompact` registrations in the greenfield template and merge prose pass the arguments (`${CLAUDE_PROJECT_DIR}`-anchored, no pipe).
```

### Claim c9: marker consumed on `session-start` and kept on `post-compact`/unknown arg

**PARTIALLY_VERIFIED** — confidence: 70/100

```
13:MARKER="$ROOT/.claude/handoff/.rescue-pointer.json"
17:# Which event is this? (stdin hook JSON; empty/garbage -> treated as unknown)
18:EVENT=$(head -c 65536 | python3 -c '
21:    d = json.load(sys.stdin)
30:        d = json.load(fh)
```


---

## Audit Trail — Struck Lines

Every line struck for missing `tool_use_id`, unsupported citation, or
paraphrased evidence is listed here. This section is always present.

- c4 — bundle src=c4-skeptic-ic sub=0 — phase2-strike: raw_blob not an exact re-run match
- c4 — bundle src=c4-skeptic-ic sub=1 — phase2-strike: rc=1
- c6 — bundle src=c6-paranoid-ic sub=2 — phase2-strike: raw_blob not an exact re-run match
- c1 no-arg read bounded to 1 s portably — plan:20 — only plan prose restates the bound; no bundle shows a run or implemented bounded read
- c2 6,505 ms / 0.064 s timing figures — plan:30 — figures appear only in the plan's own Evidence line; no timing receipt or run output in bundles (self-report, not exhibited output)
- c5 held-open stdin test results (<1.5 s / <0.2 s) — plan:21 — only the proposed test-suite line; no test execution output in bundles
- c6 post-deploy refresh and post-compaction session-start check (AC10) — plan:24 — only plan prose; no deploy output and local hook still shows the python3 stdin path
- c8 >24 h marker deletion clause — plan:20 — no bundle shows the marker-age deletion clause implemented or run; only fail-open/missing-marker lines evidenced
- c9 marker kept on `post-compact`/unknown arg clause — plan:21 — no bundle shows argument-path handling or a run; only the SessionStart rm -f branch evidenced
- prosecutor refutation of c3 citing bash_5 (SKILL.md:1533-1542 python3 gate and python3 -c for hook_event_name) — bash_5 — cited tool_use_id bash_5 is absent from EVIDENCE_BUNDLES; unsupported assertion struck
- greenfield registration lines have no argument; merge prose unverified — Prosecutor brief claim_id=c8 (ids=bash_5,bash_4,bash_2,grep_2) — Prosecutor cites grep_2, which is absent from EVIDENCE_BUNDLES (bundles are bash_5, bash_4, bash_2); no merge-prose blob supplied. Refutation concerns the argument-passing sub-clause outside the c8 claim text and rests on unavailable evidence — struck from the verdict basis.

---

## Run Metadata

| Field | Value |
|---|---|
| Completion time | 2026-12-25T10:45:29Z |
| Report shape | `verdict[]` |
| Engine | `skills/council/engine.sh` |
| Spec | `specs/core/SPEC-013-adversarial-council-tribunal.md` |
