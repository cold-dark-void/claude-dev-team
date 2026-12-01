---
name: retro-gate
description: |
    Phase-1 friction gate for /retro. A fast, deterministic, LLM-free heuristic
    that scans a Claude Code session JSONL and decides whether the session
    contained enough friction to warrant a deep retrospective. Used by /retro,
    /kickoff, and /orchestrate to suppress no-op runs on smooth sessions.
user-invocable: false
---

# retro-gate

The gate is a **filter, not a judge**. It exists so `/retro` can stay quiet on
smooth sessions and only spend subagent budget when something actually went
wrong. False positives are the dominant failure mode — users will disable
`/retro` if smooth sessions get flagged. Calibration bias is therefore "prefer
under-triggering."

## Invocation

```
bash skills/retro-gate/gate.sh <absolute-jsonl-path>
```

Reads from argv[1], writes one line of JSON to stdout, always exits 0.
Schema-drift warnings (no known JSONL fields seen in first 50 lines) go to
stderr so callers can `grep` stdout safely.

Override the trigger threshold via env var:
```
RETRO_THRESHOLD=7.5 bash skills/retro-gate/gate.sh /path/to/session.jsonl
```
Default threshold is `5.0`.

### Hybrid S2 ledger (SPEC-012 M4)

When a session is **ledger-covered** (≥1 well-formed row in
`$MROOT/.claude/retro/friction.jsonl` for that `session_id`), **S2 only** is
derived from the ledger; **S1/S3/S4/S5 always come from the transcript**.
Uncovered / missing / unreadable ledger → full transcript path for all signals
(pre-CDV-186 behavior). Ledger wiring is installed by `/setup orchestration`
only (handler: `.claude/hooks/friction-capture.sh`); `/retro` never installs hooks.

| Env | Default | Purpose |
|-----|---------|---------|
| `FRICTION_LEDGER` | `$MROOT/.claude/retro/friction.jsonl` | Ledger path override (tests) |
| `FRICTION_LEDGER_MAX_LINES` | `10000` | Capture-side rotation (lines) |
| `FRICTION_LEDGER_MAX_BYTES` | `5242880` | Capture-side rotation (bytes) |
| `RETRO_FORCE_TRANSCRIPT_S2` | unset | `1` → ignore ledger coverage for S2 |

Ledger line schema (no payload bodies):
```json
{"ts":"<ISO-8601>","session_id":"<id>","event":"<PostToolUseFailure|PermissionDenied|StopFailure>","tool":"<name or empty>","path":"<optional>"}
```

Ledger → S2: each of the three event types is an error observation; ≥2
consecutive events in append order form one run (no success reset on ledger).
S2 ids may be synthetic (`ledger:<event>:<ts>`).

## Output schema

```json
{"score":11.5,"passed":true,"threshold":5.0,"signals":[
  {"name":"S1","count":2,"ids":["00000000-0000-4000-8000-000000000004","00000000-0000-4000-8000-000000000002"]},
  {"name":"S3","count":1,"ids":["00000000-0000-4000-8000-000000000005"]}
]}
```

`signals[].ids` are the message UUIDs that anchored each match. They are
passed forward to the phase-2 deep-read subagent so it can quote real
evidence rather than re-scanning the whole transcript.

## Signals

| #  | Name              | Detection                                                                                                          | Weight | Cap |
|----|-------------------|--------------------------------------------------------------------------------------------------------------------|--------|-----|
| S1 | Explicit reject   | Regex on real (non-meta) `type=user` text after unwrapping `<user_query>` (Grok): `\b(revert\|stop\|wrong\|don'?t\|why did you\|why would you\|why merge\|no that'?s\|undo\|that'?s not\|nope\|wtf\|fuck(?:ing)?)\b` | 3.0    | 3   |
| S2 | Tool error run    | **Transcript (default / uncovered):** a run of >=2 consecutive `tool_result.is_error:true` blocks; reset by a successful result or a real user turn. **Ledger-covered:** ≥2 ledger friction events for the session in append order (one continuous run; no success reset). Hybrid: ledger supplies S2 only when covered; see above. | 2.0    | -   |
| S3 | Edit loop         | >=3 `Edit`/`Write`/`MultiEdit`/`NotebookEdit` tool_uses on the same `file_path` within 10 assistant turns; one score per file. Scores only windows with an intervening tool error or S1 rejection (CDT-125). A clean multi-edit, whether Write-first or pre-existing, never scores. | 2.5    | -   |
| S4 | Assistant retry   | Regex on assistant text: `\b(let me try again\|let me try a different\|that didn'?t work\|actually,? let me\|sorry,? let me\|my mistake\|i'?ll try)\b` (see `S4_RE` in gate.sh) | 1.5    | 3   |
| S5 | Terse follow-up   | Real user message of <=3 words after the most recent assistant turn of >=500 chars, excluding slash-command invocations and approval acknowledgements (see below). **Scores only** when a scored transcript S1–S4 overlaps the preceding exchange `(L0, L]` (CDT-212): `L0` = previous non-wrapper, non-meta `type=user` (`-1` if none). S1, S2, and S4 share `L0 < s <= L`. Isolated S5 contributes 0 and is omitted from `signals[]` / `--why` when the filtered count is 0. Ledger S2 does not unlock S5. Cap applies after this filter. Candidate detection (CDT-124/129) is unchanged. | 1.0    | 4   |

`score = sum(weight * min(count, cap))`. Sessions are flagged when
`score >= RETRO_THRESHOLD`.

### Why these weights

- **S1 alone (one match) does NOT trigger** (3.0 < 5.0). A single grumpy
  word should not be enough.
- **S1 twice triggers** (6.0). Two explicit rejects is a real signal.
- **S3 (one thrashing file) alone does NOT trigger** (2.5). Edit loops happen
  in healthy refactors.
- **S3 + S2** triggers (4.5+). Thrashing while errors compound is friction.
- **All weak signals together** (S4 + S5 capped) ≈ 8.5, which trips the gate
  only when retries and disengaged user turns both pile up **in overlapping
  exchanges**. Isolated S5 never stacks with a distant sub-threshold S3
  (CDT-212): a scoring S3 (2.5) plus later terse follow-ups in new exchanges
  stays at 2.5.

The bar is intentionally "two independent signals or one very strong one."

### False-positive guards

System-injected `type=user` messages (`isMeta: true`) are skipped for S1 and
S5. Slash-command loads, skill instructions, and `<local-command-caveat>`
wrappers all arrive on the user channel and routinely contain words like
"stop", "don't", "wrong" inside plugin documentation. Without this guard the
gate trips on every session that loads a skill.

S5 also treats short approval as engaged, not disengaged — a terse "ok" is a
green light, not friction. A message suppresses S5 if its word set intersects
this 19-token allowlist (case-insensitive, leading/trailing `.,!?` stripped,
apostrophes removed so `don't` → `dont`): `waive`, `ok`, `okay`, `yes`, `sure`,
`proceed`, `done`, `approved`, `ship`, `merge`, `lgtm`, `ack`, `go`, `yep`,
`yup`, `fine`, `agreed`, `approve`, `accept` — **unless** the same message also
contains a negation token (CDT-129): `dont`, `no`, `not`, `never`, `stop`,
`wrong`, `nope`, `nah`, `hold`, `wait`, `cancel`, `reject`, `denied`. So
`"accept, anything else?"` stays approval, while `"dont accept"` / `"no, accept"`
still register as S5 **candidates** (not approval-suppressed). Scoring still
requires local S1–S4 (CDT-212): `"dont accept"` keeps S5 via same-turn S1;
`"no, accept"` drops unless another scored S1–S4 overlaps that exchange. Separately, a message that is the single bare token `y` is
always treated as approval — but only when `y` is the *entire* message, via a
whole-message check, not a word-set membership check. `y` is deliberately kept
out of the 19-token allowlist above: that allowlist matches on **any** word in
the message, and `y` is common enough as an ordinary word (not just an
abbreviation for "yes") that folding it in would false-suppress real friction
— "y tho" and "y not" would both wrongly count as approval. The whole-message
check keeps `y` narrow: only a lone `y` (optionally with leading/trailing
`.,!?`) suppresses S5; "y" as one word among several does not. Slash-command
invocations (message starts with `/`, after stripping leading whitespace) are
excluded from S5 independently of both approval checks.

Tool-result blocks (which also live inside `type=user` messages) are never
treated as user input.

Clean draft-polish (Write-then-polish of a session-created path with no
intervening tool error or user rejection) is an intentional under-trigger:
those paths are fully exempt from S3, not merely discounted on the first Write.

## Calibration loop (`--why`)

`/retro --why` re-runs the gate and prints the signal table:

```
Session: <id>
Score: 5.5 / 5.0 (passed)
Matched signals:
  S1 (explicit reject) x2  — 00000000-0000-4000-8000-000000000004, 00000000-0000-4000-8000-000000000002
  S3 (edit loop)       x1  — 00000000-0000-4000-8000-000000000005
Signals NOT matched: S2, S4, S5
```

This is the only debugging surface. There is no telemetry. Tune weights and
regexes in `gate.sh` based on dogfood feedback — every constant is at the top
of the python block.

## Performance

The script makes a single pass over the JSONL with stateful per-turn tracking.
Measured on real sessions:

| Lines   | Size  | Wall time |
|---------|-------|-----------|
| 185     | 1.0M  | <50ms     |
| 689     | 1.4M  | <50ms     |
| 2808    | 7.1M  | ~50ms     |
| 3957    | 8.9M  | ~60ms     |

Well under the 2-second budget for 10k lines.

## Engine

`python3` is required. The per-turn state machine (sliding edit-window,
consecutive-error runs) requires it. If `python3` is absent the script
emits a JSON error verdict and exits 0.

## Schema-drift detection

If the gate processes a non-empty file and sees zero of the known top-level
JSONL fields (`type`, `uuid`, `message`, `parentUuid`, `sessionId`,
`timestamp`) in the first 50 lines, it writes a warning to stderr. Claude
Code's JSONL format is not a stable public API; this warning is the early
signal that field names changed and the gate needs updating.

## Scheduled retro helpers (CDV-190)

Phase-1 gate ownership is unchanged. These pure-bash helpers support the
scheduled `/retro --all --auto` path (report + concurrency + optional webhook).
Wired from `skills/retro/SKILL.md` only when both flags are set. Full schedule
scaffold: `docs/runbooks/scheduled-retro.md`.

### `write-scheduled-report.sh`

```
bash skills/retro-gate/write-scheduled-report.sh \
  --mroot <MROOT> --mode all-auto \
  [--scanned N] [--skipped N] [--gated N] [--deep N] \
  [--applied-file PATH] [--followup-file PATH] \
  [--duplicate-file PATH] [--observations-file PATH] \
  [--summary TEXT] [--note TEXT]
```

- Writes `$MROOT/.claude/retro/scheduled-YYYY-MM-DDTHHMMSSZ.md`
- Prints absolute report path on stdout; exit 0 on success, 1 on usage/IO error
- After write: keeps newest **12** `scheduled-*.md` (never touches `friction.jsonl` or the lock)
- Empty/smooth runs: pass `--note "…"` for a short observable report (S3)
- If `AGENT_WEBHOOK_URL` is set: fail-open POST (`event=scheduled_retro`, path + counts only) — not CDV-210

### `scheduled-lock.sh`

```
bash skills/retro-gate/scheduled-lock.sh acquire <mroot>   # stdout: owner token; 0 ok; 2 held; 1 error
bash skills/retro-gate/scheduled-lock.sh release <mroot> <token>   # 0; deletes only when <token> matches
```

- Lock: `$MROOT/.claude/retro/scheduled.lock` (`pid\nts_epoch\ntoken\n`)
- Acquire writes a complete file, then publishes it with `link`. A second acquire while the lock is fresh exits 2. Release renames the lock aside and deletes that inode only when the token matches
- TTL **2h** (7200s); a stale lock is stolen by rename, then exclusive create
- Release with no token, or with a token that does not match, leaves the lock in place (exit 0)
- A missing lock is fail-open (exit 0)
- `skills/retro/SKILL.md` Step 1b stores the token at `$MROOT/.claude/retro/scheduled.owner`. `invoke-scheduled-report.sh` writes the report and releases with that token. Step 1b does not release the lock
- Concurrent scheduled runs: acquire rc 2 → print skip line, exit 0, no report

### `hint.sh`

```
bash skills/retro-gate/hint.sh
```

Non-blocking friction hint for `/kickoff` and `/orchestrate`. It locates `gate.sh` beside itself and prints a one-line hint. A missing session is a no-op. Test: `bash skills/retro-gate/hint-test.sh`.

### `classify.py` and `parse_results.py`

`classify.py` reads RAW proposal TSV on stdin and writes CLASSIFIED TSV. `--mode all` drops patterns that occur in only one session, then caps. `TIGHTEN` column 4 is the merged sentence. `parse_results.py` collapses tabs and newlines in a field and recomputes `anchor_id` from the turn, the claim, and the source. The Step 4d fence imports it. The model `anchor_id` is not stored.

```
bash skills/retro-gate/classify-test.sh
```

### `parse-args.sh`

```
PARSED=$(bash skills/retro-gate/parse-args.sh "$@") || exit 1; eval "$PARSED"
```

- The one `/retro` argument parser. `skills/retro/SKILL.md` Steps 1 and 2 call it after they read
  `$ARGUMENTS` through a quoted heredoc and split it with `set -f; set -- $ARGS; set +f`
- Prints `MODE`, `AUTO`, `WHY`, `EXPLICIT_SID`, `HOST` and `HOST_EXPLICIT` as `printf %q`
  assignments; a value is data, never code. Exit 1 with one `error:` line on a bad `--host`
  value, a missing `--host` value, or `--all` with a session id. An unknown `--flag` is warned
  about and skipped

### Tests

```
bash skills/retro-gate/test.sh                      # gate / hybrid / S3 / S5
bash skills/retro-gate/write-scheduled-report-test.sh
bash skills/retro-gate/scheduled-lock-test.sh
bash skills/retro-gate/scheduled-retro-test.sh
bash skills/retro-gate/test-w1-21.sh
bash skills/retro-gate/test-retro-fences.sh
bash skills/retro-gate/trial-meta-test.sh            # CDV-200
bash skills/retro-gate/trial-review-test.sh          # CDV-200
bash skills/retro-gate/parse-args-test.sh            # the one /retro argument parser
bash skills/retro-gate/hint-test.sh                  # kickoff / orchestrate hint
bash skills/retro-gate/friction-capture-test.sh      # ledger capture hook
bash skills/retro-gate/classify-test.sh              # repeat filter, TIGHTEN merge, anchor id
```

## Directive trial helpers (CDV-200 / SPEC-001 M1–M8)

Retro-born team-agent directives start as **trials** with inline HTML-comment
metadata. After the review window, `/retro` compares gate scores (baseline vs
in-trial) and emits KEEP/REVERT. Pure subprocess CLIs — never sourced.

### `trial-meta.sh`

```
bash skills/retro-gate/trial-meta.sh parse <line>
# → text\tstart\tsource\treview_after   exit 1 if no meta

bash skills/retro-gate/trial-meta.sh annotate \
  --text T --start YYYY-MM-DD --source SESS#ANCHOR --review-after 10-sessions

bash skills/retro-gate/trial-meta.sh strip <line>
# → bare directive (comment removed)

bash skills/retro-gate/trial-meta.sh is-elapsed \
  --start D --review-after N-sessions|D-days \
  --session-mtimes-file F [--today YYYY-MM-DD]
# → true|false
```

Annotation form (same numbered line):
```
3. Always run bash -n <!-- trial start=2026-07-03 source=uuid#msg review-after=10-sessions -->
```

### `trial-review.sh`

```
bash skills/retro-gate/trial-review.sh --mroot PATH \
  [--scope current|all] [--projects-root PATH] [--today YYYY-MM-DD] \
  [--session-scores-file PATH]   # tests: sid\tscore\tmtime_epoch
# stdout TSV KEEP|REVERT rows; DEFER → stderr only
# Does NOT write directives.md

bash skills/retro-gate/trial-review.sh --record-decision --mroot PATH \
  --agent A --directive D --source S --trial-start T \
  --baseline-mean M --baseline-n N --baseline-ids id1,id2 \
  --in-trial-mean M --in-trial-n N --in-trial-ids id3,id4 \
  --decision KEEP|REVERT --decided-by user|auto
# appends one NDJSON line to $MROOT/.claude/retro/directive-history.jsonl
```

**Decision rule (D5):** if `n_baseline < 2` or `n_in_trial < 2` → DEFER;
elif `mean(in_trial) < mean(baseline)` → KEEP; else REVERT (ties → REVERT).

**MVP limitation:** scores are project-session level (not agent-filtered).
Gate semantics unchanged — `gate.sh` is the only scorer.

Wired from `skills/retro/SKILL.md` Step 5.5 (review) and Step 6 apply (NEW tag +
audit after KEEP/REVERT). Outcomes always route through `/adjust-agent`.
