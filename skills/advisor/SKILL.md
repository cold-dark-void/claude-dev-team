---
name: advisor
description: |
    Advisor probe/finalize spawn seam (SPEC-039 T6). Two-phase seam — Bash
    cannot spawn agents. Probe is deterministic and never spawns; finalize
    records rulings. Driven by the orchestrator. Agent-internal — not a
    user slash command.
user-invocable: false
---

# advisor — probe/finalize spawn seam (SPEC-039 T6)

Bash cannot spawn agents. The advisor runs as a two-phase seam the orchestrator
drives:

1. `probe` — deterministic, never spawns. Decides one action:
   `spawn | cache-hit | refuse | cap`.
2. Caller spawns the advisor Agent natively (host Agent tool) when
   `action=spawn`, then runs `finalize` with the ruling.
3. `finalize` — the only place outcomes are recorded (and, from T9/C8, the
   only place decision cards are written).

## Probe

```bash
bash skills/advisor/ask.sh probe --trigger a|b|c|d --question TEXT \
  [--evidence-dir PATH] [--run-id ID] [--epic-id ID] [--bc N] [--model MODEL]
```

stdout: exactly one JSON object
`{action, model, spawn_request_path, cached_ruling_path, reason}`.

Each probe owns its own probe-sequence dir: `probe` allocates
`runs/<run_id>/<trigger>-<n>/` (`a-1`, `c-1`, `c-2`, …) from the per-trigger
counter and writes `spawn-request.json` there, so a later probe of the same
run can never read an earlier trigger's ruling (CDT-588). `counters.json`
stays at `runs/<run_id>/` — the M26 caps are per-run. The probe's dir also
holds `gate-mode.json` on a trigger-(c) probe (the gate that owns the ruling
vocabulary), and the `status.json`, `ruling.json`, `advisor-object.json`, and
`class-verify.jsonl` that finalize records.

Model resolution (SPEC-039 M8/M36/M37 own the rule): `--model` wins over the
ambient `ADVISOR_MODEL` env, and either override wins over the Model map and
enables an unmapped advisor. A token MUST match `[A-Za-z0-9._:+@~/-]+`; `null`
and `--clear` are reserved. `ask.sh` validates an ambient `ADVISOR_MODEL` even
when `--model` wins, and refuses with `advisor model invalid` rather than fall
back silently. A duplicate `--model` exits 64. An override that replaces a
mapped choice warns on stderr. The caller passes the run's model explicitly with
`--model` on both `ask.sh probe` and `appeal.sh gate`. The question hash stays
model-blind, so a cache hit is still free — and it reports the model that
produced the cached ruling, not the one this run asked for. The override is
per-run and never written to a Model map layer; a durable choice is
`/setup models set advisor <model>`.

- `spawn` — caller spawns the advisor with `model`; drive it with
  `spawn_request_path` (run dir `spawn-request.json` carries the question,
  hash, model, evidence dir).
- `cache-hit` — `cached_ruling_path` holds the ruling; spawn nothing. Free
  (no cap increment).
- `refuse` — do not spawn. Unmapped model → reason `advisor not configured`
  (never a tier default — SPEC-039 M36).
- `cap` — do not spawn. Reason names the exhausted budget.

Re-entrant probe (advisor lock already held) exits 64.

## Finalize

```bash
bash skills/advisor/ask.sh finalize --run-id ID --ruling-file PATH
bash skills/advisor/ask.sh finalize --run-id ID --timeout
bash skills/advisor/ask.sh finalize --run-id ID --spawn-fail
bash skills/advisor/ask.sh finalize --run-id ID --refuse
```

`--ruling-file` validates the ruling against the vocabulary of the probe it
finalizes, then the M18 shape (`confidence` integer 0–100,
`evidence[].locator` `path:line`, `evidence[]` non-empty):

| Probe trigger | Vocabulary | Owner |
|---------------|-----------|-------|
| `a`, `b` | `AGREE\|CONTRADICT\|INSUFFICIENT` | M18 |
| `c` | the gate-mode vocabulary for the gate in the probe's `gate-mode.json` (`appeal-c`: `halt-stands\|re-council`, M21) | `gates.sh` (read through `gates.sh vocab --bc <gate-id>` — no second copy here) |
| `d` | `auth-relevant\|not-auth-relevant` | M39 |

Any other value exits 64. A trigger-(c) finalize with a missing
`gate-mode.json` (or one that names no gate) fails closed with 64: the
vocabulary is undetermined, so nothing is recorded (CDT-588).

finalize is given `--run-id` only, so it resolves the run's CURRENT probe dir:
`counters.json` `.last_probe.dir`, else the newest
`runs/<run_id>/<trigger>-<n>/` holding a `spawn-request.json`, else the run dir
(the pre-CDT-588 layout). `skills/advisor/probe-dir.sh` owns that rule. A
`--ruling-file` that lives inside the run dir under a DIFFERENT probe sequence
is treated as absent: exit 64, no status, no ruling, no cache, no card — a
stale ruling from an earlier trigger is never consumed.

A valid ruling is written to the question-hash cache — the next identical
probe is a free cache-hit.

`--timeout`, `--spawn-fail`, `--refuse` record run status only. A timeout is
never a partial ruling: nothing is cached, so a retry probe is a fresh spawn
(retries count against caps).

### Decision card (SPEC-039 M28/M29/M30)

A `--ruling-file` finalize writes the decision card when the caller also passes
ALL five card-context flags: `--card-workflow <orchestrate|kickoff|epic>`,
`--card-ticket <id>`, `--card-gate <scope-confirm|plan-approve|ship-choice>`
(the enclosing run's closest canonical gate), `--card-iteration <n>` and
`--card-run-start-epoch <n>`. Without them, finalize records outcomes only
(no card) — the C4 behavior is unchanged. The card is written via
`skills/autopilot/append-card.sh --advisor-json` with `actor: advisor`,
`decided_by: auto`, `bump: null`, and rationale
`trigger=<t> ruling=<r> model=<m>`; the M30 advisor object is written to
`runs/<run_id>/<probe>/advisor-object.json` (the probe's own dir) and passed as
a file path (never embedded
in argv). The M29 map: `AGREE` + confidence ≥ 80 → `decision: proceed`,
`blocking_condition: null`; `CONTRADICT`, `INSUFFICIENT`, or confidence < 80 →
`decision: halt`, `blocking_condition: 7`. A BC7 card carries the ruling confidence when it is below 80,
else fail-closed 0 — append-card cross-field invariant (b) rejects a BC7 card
at confidence ≥ 80 (the M14(b) CONTRADICTED→0 precedent). The card is written
BEFORE the cache: a writer reject exits 64 and leaves nothing cached, so a
retry re-spawns instead of losing the card. A status finalize rejects card
context (exit 64).

## Trigger (b) — classifier and static checks (SPEC-039 M13–M19, CDT-564)

The mechanical front-end decides WHEN a trigger-(b) probe is warranted; the
probe itself is the two-phase seam above. Order at every hook point
(wave-plan write: `skills/orchestrate/steps/06-design.md`, `07-tasks.md`,
and mid-run rewrites; disposition write: `12-wrap.md`,
`skills/epic/mode-b-execute.md` B.5, `skills/backlog/SKILL.md` close):

1. `classify.sh` — deterministic POSIX-ERE scan, no LLM, no spawn. CLI:
   `classify.sh --kind wave-plan (--file PATH | --text TEXT) [--run-id ID]`
   or `classify.sh --kind disposition --action <close|block|descope|reassign>
   (--file PATH | --text TEXT) [--run-id ID]`; stdin is scanned when neither
   `--file` nor `--text` is given. stdout is
   exactly one JSON array of hits
   `{"trigger":"b","class":"identity|disposition","span":...,"question_hash":...}`;
   empty array = no fire (silent skip, M17). `--kind disposition` fires its
   structured hit only for `--action close|block|descope|reassign` (M15 —
   never scanned from prose). With `--run-id`, a zero-hit scan appends one
   `class=miss-sample` row to `runs/<run_id>/shadow.jsonl` when
   `sha256(input) % 10 == 0` and never spawns (M17).
2. `static-check.sh run --question <hit span> --evidence-dir DIR --run-id ID`
   — cheap pre-probe checks before the probe is spent (M19): `command -v`
   per candidate token, repo-docs grep, and `pacman -Q` / `file` / `strings`
   only when `ADVISOR_STATIC_HOST_CMDS=1` (host safeguards). Every output
   lands as a file in the evidence dir; docs hits are `path:line` locators;
   `static-check.json` holds paths and exit codes, never embedded prose.
   It prints the question hash and writes a receipt —
   `static-check.sh verify --run-id ID --question-hash H` exits 0 only after
   the run. Probe MUST NOT start without it (M19).
3. `ask.sh probe --trigger b ...` — the seam above. `ADVISOR_SKIP_TRIGGER=1`
   bypasses steps 1–2 interactively; advisor off means both skip silently.

## Trigger (a) — restricted gates + shadow (SPEC-039 M23–M25, CDT-563)

`skills/advisor/gates.sh` is the deterministic trigger-(a) gate (subprocess CLI,
never sourced). The orchestrator runs it before any
`ask.sh probe --trigger a --bc <id>` (fence in `skills/autopilot/self-answer.md`
§3g):

1. `allow --bc <gate-id>` — exit 0 only for the M24 allowed set: `bc7`,
   `bc2-diagnosis`, `bc6-diagnosis`, `bc1-mis-fire` (plus `class-verify`,
   the CDT-589-C3 trigger-(d) fence id, and `appeal-c`, the CDT-588
   trigger-(c) appeal gate). The M23 denylist — `bc3`,
   `bc8`, `bc6-extension`, `bc1-as-human-preference` — and any unknown id exit
   64 with a stable refusal reason on stderr
   (`advisor gate refused: <id> ... — SPEC-039 M23 denylist`) and an
   `allowed: false` JSON object on stdout. A denied id is structurally
   unreachable: no probe, no spawn.
2. `ruling --bc <gate> --ruling <ruling>` — the M24 outcome vocabularies:
   `bc2-diagnosis`/`bc6-diagnosis` accept only `halt|decompose` (proceed can
   never be emitted, exit 64 otherwise); `bc1-mis-fire` accepts only
   `halt-stands|mis-fire`; `bc7` accepts the M18
   `AGREE|CONTRADICT|INSUFFICIENT`; `appeal-c` accepts the M21 authority words
   `halt-stands|re-council` (CDT-588). `vocab --bc <gate-id>` prints that
   table entry as `{gate, vocabulary:[…]}` — the one home of the list, read by
   the trigger-(c) finalize.
3. `shadow --run-id ID --bc <gate> --ruling <ruling> [--question TEXT]
   [--card-context FILE]` — records an allowed ruling as SHADOW: one
   `class=gate-shadow` row (bc, ruling, question, card context, ts) appended
   to `runs/<run_id>/shadow.jsonl`. The ruling is never auto-applied
   (`applied: false`) — the human decides. The first N=5 runs
   (`ADVISOR_SHADOW_N`, only lowers) are the measured window; the mode stays
   `shadow` at and after the boundary. Growth past shadow is a human config
   edit — no code path transitions the mode (M25). `gate-mode.json` (gate id,
   counter, mode) is written in the run's current probe dir, falling back to
   the run dir when the run holds no probe.
4. `mode --run-id ID` — prints `{"mode":"<mode>","shadow_used":N,"shadow_n":N}`:
   `mode` is `enforce` when the human config `ADVISOR_ENFORCE` is validly on,
   else `shadow` (M25: the mode value transitions only from the human config,
   never from code). The config defaults off/absent; `1|true|on` enable,
   `0|false|off` are explicit off; any other value is junk — one stderr line
   and off, never parsed as code (CDT-589-C5).
5. `apply --run-id ID --bc bc1-mis-fire --ruling mis-fire --confidence <0-100>`
   — the deterministic CDT-589-C5 clear decision for the Step 6c BC1 halt:
   exits 0 with `applied: true` only for the opt-in enforce config + `mis-fire`
   at confidence ≥ 80; every other outcome (config off/junk, another gate id, a
   denylisted id, `halt-stands`, confidence < 80) is `applied: false` — the
   halt stands. Usage/validation failures exit 64; the caller fails closed.
6. Subprocess form: `gates.sh mode --run-id ID` — never sourced.
   Full form: `gates.sh shadow --run-id ID --bc <gate> --ruling <ruling>` — every allowed ruling logged as SHADOW.
## Trigger (c) — council-residue appeal (SPEC-039 M20–M22, CDT-561)

Council always runs first (M20). After a council verdict, the orchestrator
(including `/review-and-commit`, `skills/autopilot/ship-gate-council.md` §4a)
may ask for a second opinion — only on residue:

1. `appeal.sh gate --meta <report>.finalize-meta.json [--report <report>]
   [--run-id ID] [--model MODEL]` — deterministic. `residue.sh` classifies the sidecar
   (`below-threshold`, `contradicted` (CONTRADICTED/FABRICATED), `unverified`,
   `degraded` (`self-verified` mode or report banner), default threshold 80).
   A clean pass exits 0 with no output and writes nothing — zero advisor
   calls (M20). Advisor off or `ADVISOR_SKIP_TRIGGER=1`: silent skip. On
   residue with the advisor on: stages the appeal evidence under
   `runs/<run_id>/appeal-evidence/` (advisor state root — structurally
   OUTSIDE the council bundle set, M22) and prints the `ask.sh probe
   --trigger c` action JSON (reserve c=2). The probe allocates its own dir
   (`runs/<run_id>/c-<n>/`) and records `gate-mode.json` naming `appeal-c`
   there, so the appeal never reads a ruling an earlier trigger left in the
   same run (CDT-588). Spawn/finalize per the seam
   above.
2. `ask.sh finalize` on that probe validates the ruling against the
   trigger-(c) vocabulary the gate mode names — `halt-stands|re-council`
   (M21): `halt-stands` sustains the halt, `re-council` asks for the fresh
   pass. A trigger-(a) value (`AGREE`, `CONTRADICT`, `INSUFFICIENT`) exits 64,
   and a missing `gate-mode.json` fails closed (exit 64) with nothing recorded
   (CDT-588).
3. `appeal.sh authority --ruling-file <ruling> [--run-id ID]` — the M21
   authority fence. `AGREE` and `halt-stands` → `sustain-halt` (the halt
   stands; the appeal
   outcome MUST NOT persist any proceed/ship state); `CONTRADICT`,
   `INSUFFICIENT`, and `re-council` → `re-council` (fail-closed): a FRESH council pass with
   new tool evidence decides — the appeal's word alone never ships
   (CONTRADICTED → fresh council pass only). Never `proceed`. With
   `--run-id`, writes `runs/<run_id>/appeal.json` with the provenance key
   `advisor_appeal: true`.
4. `appeal.sh check-bundle-set --file <bundle set>` — M22 injection guard:
   exits 64 when any object in a council bundle set carries
   `advisor_appeal`, so advisor-gathered evidence cannot enter the bundle
   set; the labelled record lives under the advisor state root instead.

End-to-end order: `gate` → `probe` → `native spawn` → `finalize` → `authority`.

Authority recipe (PATH form): `appeal.sh authority --ruling-file PATH [--run-id ID]` emits exactly one JSON object `{authority, advisor_appeal: true, ruling, confidence}` on stdout.

`residue.sh` classifies the sidecar into four kind objects, each with the
span `{present, count, items|reasons}`: `below_threshold`, `contradicted`,
and `unverified` carry `{present, count, items}`; `degraded` carries
`{present, count, reasons}`; the object also carries `threshold`.

## Trigger (d) — class verify (CDT-589-C3, SPEC-039 M38–M41)

Step 6c (`skills/orchestrate/steps/06-design.md`) asks the advisor ONCE per
run whether a deterministic `ticket_class: auth-secrets` classifier hit
deserves the plan-scope security council. The mechanical classifier decides
WHEN; this trigger decides WHETHER the council is demoted.

| Field | Value |
|-------|-------|
| trigger | `d` — `ask.sh probe --trigger d` (reserve 1 per run, M26; global 5 unchanged) |
| allow fence | `gates.sh allow --bc class-verify` (M24 set extended; the M23 denylist is unchanged) |
| ruling | `auth-relevant` or `not-auth-relevant` + `confidence` 0–100 — anything else exits 64 (M39) |
| evidence | the staged ticket text (title, body, ACs) as a directory (M18) |
| demotion | `not-auth-relevant` at confidence >= 80 ONLY (M40): the existing 6c skip line prints, the run continues to Step 7, the council is NOT run |
| card | demotion only: `gate: plan-approve`, `decision: proceed`, `blocking_condition: null`, `actor: advisor`, confidence = the ruling's, rationale `trigger=d ruling=<r> model=<m>` (M40; no new gate enum) |
| log | one `class-verify` row per trigger-d finalize in `runs/<run_id>/<probe>/class-verify.jsonl` (`decision: demote|council`) — precision measurement (M40) |
| fail-closed | `auth-relevant` at any confidence, confidence < 80, advisor off/unmapped, probe `refuse`/`cap`, finalize `--timeout`/`--spawn-fail` → the council runs; never a halt, never BC8 (M41) |
| demotion-only | the ruling never rewrites `ticket_class`; `none` is never raised to `auth-secrets` (M41) |

The fixed question text has ONE home — the `CLASS_VERIFY_QUESTION=` line
below. The 6c fence `sed`s it out of this file; do not copy the question
body into any other doc or fence.

```
CLASS_VERIFY_QUESTION=The deterministic keyword classifier tagged this ticket ticket_class: auth-secrets. Read the staged ticket text (title, body, ACs) and rule whether its change surface actually involves authentication, authorization, sessions, credentials, secrets, tokens, private keys, or PII handling. Rule not-auth-relevant only when the staged evidence provably touches none of those surfaces; otherwise rule auth-relevant. Reply with a ruling file holding ruling (auth-relevant or not-auth-relevant), confidence (integer 0-100), and at least one evidence item with a path:line locator into the staged ticket text.
```

End-to-end order: `gates.sh allow --bc class-verify` → `ask.sh probe
--trigger d` → (spawn) native advisor spawn → `ask.sh finalize` with the
card context (`--card-gate plan-approve`) → demotion fence. A cache-hit
probe is free and returns the cached ruling (reserve d=1 still holds for
spawn-probes: retries count).


## Caps (M26)

- Per-trigger reserves per run: `a`=3, `b`=4, `c`=2, `d`=1.
- Global per-run total 5. `ADVISOR_MAX_CALLS` only lowers the global 5
  (integer ≥ 1; any other value is ignored).
- Retries count; cache hits are free and never increment.
- A probe increments only its own trigger's counter plus the run total
  (`runs/<run_id>/counters.json`); it never spends another trigger's reserve.
  That counter is also the probe's sequence key: probe `c` with `c` at 0
  allocates `c-1`, the next one `c-2` (CDT-588).
- Epic children share an epic-level total, default 8, stored at
  `.claude/advisor/epic/<epic_id>/counters.json`.
- Exhaustion → `action=cap`, no spawn. Under autopilot the caller maps
  unavailable (unconfigured / timeout / spawn-fail / cap with no cache) to
  BC8 (M27) — this seam only reports. The halt card (exact marker
  `advisor unavailable — fell back`, `blocking_condition: 8`) is written by
  the caller per `skills/autopilot/self-answer.md` §3g; interactively the
  run continues with the fallback and does not halt.

## State

All state lives under `$MROOT/.claude/advisor/` (gitignored): `lock`,
`runs/<run_id>/` (counters, shadow log, appeal record and evidence,
static-check receipts) with one dir per probe at
`runs/<run_id>/<trigger>-<n>/` (spawn-request, gate-mode, status, ruling,
advisor-object, class-verify log), `cache/<hash>.json`,
`epic/<epic_id>/counters.json`. Question hash = sha256 of trigger +
whitespace-normalized question + evidence-dir content hash (sorted rel paths +
file sha256s), so changed evidence is a new question.

This CLI is a subprocess — never source it. It never reads the bot token and
never touches the intercom spool.
