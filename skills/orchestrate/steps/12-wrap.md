<!-- /orchestrate phase body. Load via SKILL.md router — current step only. -->

## Step 12: Wrap up

Suggest running `/wrap-ticket <ISSUE-ID>` for worktree removal + learnings.
- **After PR-stop:** Linear should be **In Review**; wrap after **merge** sets **Done**.
- **After master land:** Linear should already be **Done**; wrap re-applies Done
  idempotently (safety net) + local re-close.

Do **not** set Done from preference while code is still off master.

### Step 12 trigger-(b) classifier at the disposition write (SPEC-039 M13.2; CDT-564)

When the advisor is enabled for this run (`ADVISOR_ON=true`, Step 0) and
`ADVISOR_SKIP_TRIGGER` is not `1` (interactive bypass), classify the close
disposition — `--action close` (Linear Done / local re-close) — BEFORE any
ticket-state change (wrap-ticket close, Linear state change, local re-close).
A zero-hit scan is a silent skip (M17 miss sampling runs inside
`classify.sh` under `--run-id`); advisor off or bypassed, skip silently.
Other disposition actions: `block` / `descope` / `reassign` use the same
fence with that `--action` value before their state change.

```bash
# Fresh shell — re-resolve PDH (SPEC-021 C1). CDT-564 trigger-(b) classifier.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
# Later fence: the single-line PDH wrapper (skills/lib/pdh-later-fence.sh,
# CDT-502-C5) — the file's first fence already carries the full stanza.
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
if [ "${ADVISOR_ON:-}" = "true" ] && [ "${ADVISOR_SKIP_TRIGGER:-}" != "1" ]; then
  CLASSIFY=$(bash "$PDH/skills/plugin-dir.sh" file skills/advisor/classify.sh)
  HITS=$(bash "$CLASSIFY" --kind disposition --action close --text "<disposition rationale>" --run-id "<RUN_ID>") || exit $?
  if [ "$HITS" != "[]" ]; then
    # One probe per hit (reserve b=4, M26): static-check.sh first (M19), then
    # ask.sh probe --trigger b --question <hit span> --evidence-dir <evidence
    # dir> [--model "<ADVISOR_MODEL>" when Step 0 set one — SPEC-039 M37]
    # -> native spawn -> finalize, per skills/advisor/SKILL.md. A halt
    # outcome (BC7/BC8) MUST NOT apply the state change: emit task_blocked
    # per cross-cutting.md Tier B and return control.
    echo "advisor trigger-(b) hits at the disposition write: $HITS" >&2
  fi
fi
```

### Ship-history before `Orchestration complete` (SPEC-010 H5/H9; CDT-188)

On **master-land** paths (interactive squash, autopilot `merge` release **or**
land-no-release, resume-ship), **before** printing the `Orchestration complete`
banner:

- Require a clean `check-ship-history.sh --since $SHIP_START` result (same
  install-aware resolve as Step 11 ship-history gate; cite SPEC-010 H — do
  **not** restate D1–D4).
- **Dirty (H8 autopilot / H7 interactive):** print exact
  `history dirty — rewrite needed` (+ evidence). **MUST NOT** print
  `Orchestration complete`. **MUST NOT** claim Linear Done if not already
  blocked at Step 11. Halt; leave rewrite to human confirm (H7) or clean re-check.
- **PR-stop:** may print the banner with Tracking `Linear In Review (PR)` —
  ship-history gate does not apply (no master land).

### The CI verdict reads inside the turn (SPEC-044 CDT-812 AC2)

When the closeout needs CI-green evidence — a PR-stop with checks still
running, or a master land that must show a green lane — read the verdict
**inside the turn**. Poll `skills/ci-watch/poll.sh` in a bounded loop and stop
on one of its terminal words.

You MUST NOT hand the CI wait across the turn boundary. Do not start a monitor,
a cron (`CronCreate`) job, or the CI-watch watcher and then end the turn on the
promise of its wake-up frame. The Grok host delivers a monitor's end frame only
inside the next prompt. CDT-810 live evidence: the monitor started at
2026-12-12T05:14:55Z, exited about 05:37Z, and the host delivered its end frame
at 05:43:03Z, inside the driver's steer turn. A closeout that waits on that
frame never sees the verdict: the ticket ships, the closeout idles, and the run
stays "running".

Poll inside the turn. Fresh shell — re-resolve PDH (SPEC-021 C1):

```bash
# Fresh shell — re-resolve PDH (SPEC-021 C1). CDT-812 AC2 in-turn CI poll.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
POLL=$(bash "$PDH/skills/plugin-dir.sh" file skills/ci-watch/poll.sh)
if [ ! -f "$POLL" ]; then
  echo "ci-verdict unavailable — poll.sh not resolved"
  exit 1
fi
TICKET="${ISSUE_ID:-<ISSUE-ID>}"
CI_POLL_BUDGET="${CI_POLL_BUDGET:-8}"
CI_POLL_SLEEP="${CI_POLL_SLEEP:-60}"
case "$CI_POLL_BUDGET" in ''|*[!0-9]*) CI_POLL_BUDGET=8 ;; esac
case "$CI_POLL_SLEEP" in ''|*[!0-9]*) CI_POLL_SLEEP=60 ;; esac
[ "$CI_POLL_BUDGET" -ge 1 ] || CI_POLL_BUDGET=1
POLLS=0
VERDICT="wait"
while : ; do
  VERDICT=$(bash "$POLL" "$TICKET" 2>/dev/null || echo "wait")
  POLLS=$((POLLS + 1))
  case "$VERDICT" in
    done|fail|cap) break ;;
  esac
  [ "$POLLS" -ge "$CI_POLL_BUDGET" ] && break
  sleep "$CI_POLL_SLEEP"
done
case "$VERDICT" in
  done) echo "ci-verdict green after $POLLS polls" ;;
  fail) echo "ci-verdict fail after $POLLS polls — Step 8.5 fixer arm owns repair"; exit 1 ;;
  cap)  echo "ci-verdict cap after $POLLS polls — Step 8.5 fixer arm is capped"; exit 1 ;;
  *)    echo "ci-verdict pending after $POLLS polls — CI verdict unverified"; exit 1 ;;
esac
```

Run `poll.sh` as a subprocess; never source it. Stdout is one word: `done`,
`fail`, `cap`, or `wait`. Tune the bound with `CI_POLL_BUDGET` (cycles) and
`CI_POLL_SLEEP` (seconds per cycle); the defaults (8 cycles, 60 s) stay inside
one turn.

| Verdict | What you do |
|---------|-------------|
| `done` | Record the green evidence, then continue with ship-history and the banner. |
| `fail` / `cap` | The Step 8.5 fixer arm owns repair (`skills/orchestrate/steps/08-execute.md`). **MUST NOT** print `Orchestration complete`. Halt with the failure evidence. |
| `wait` at the budget | Report the pending verdict and the poll count. **MUST NOT** print `Orchestration complete`, and report the verdict as unverified. |

Print (master-land only when ship-history clean; PR-stop always OK):

```
Orchestration complete for <ISSUE-ID>

Timeline:
  Scope confirmed:    <timestamp>
  Plan approved:      <timestamp>
  Implementation:     <N tasks, N agents>
  Review rounds:      <total across all tasks>
  QA:                 PASS

Artifacts:
  Branch:  <branch>
  PR:      <PR URL or "not created">
  Spec:    <spec path>
  Plan:    <plan path>
  Tracking: <closed N backlog | Linear In Review (PR) | Linear Done (on master) | none (freeform)>

Next: /wrap-ticket <ISSUE-ID> after merge (sets Linear Done if still In Review)
```

---

When `[ "$ORCH_TIER" = "light" ]`: skip Step 12b friction/retro. Still print `Orchestration complete` (banner above) and suggest `/wrap-ticket`.

Otherwise (omit / `standard` / `full`):

## Step 12b: Friction check (non-blocking)

Before exiting, check the just-completed orchestration session for friction
signals. Never auto-run `/retro`. Never block.

```bash
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
HINT=$(bash "$PDH/skills/plugin-dir.sh" file skills/retro-gate/hint.sh)
bash "$HINT" 2>/dev/null || true
```

Non-blocking. Silently skipped when gate binary is absent or JSONL is not
found. No user action required.
