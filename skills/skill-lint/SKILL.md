---
name: skill-lint
description: |
    Deterministic, LLM-free linter for fenced bash blocks in plugin .md files
    (SPEC-021). Checks: C1 cross-block variable scope, C2 zsh history-expansion
    hazard, C3 zsh-fatal unguarded glob, C4 captured inline-PRAGMA sqlite poison,
    C5 PDH bootstrap-stanza drift, C6 root variable read before it is assigned in
    the same block, C7 bash-4/GNU-only constructs (declare -A, mapfile,
    readarray, local -n, ${x,,}, ${x^^}, [-1] subscripts, grep -P, bare
    sed -i, find -printf, touch -d, readlink -f) in shell fences and in
    consumer-shipped .sh under skills/ and agents/, C8 idiom
    hazards (grep -c with an echo 0 fallback, a `$$` temp path, a bare /tmp/
    path, a brace in a `${VAR:-...}` default, a "Stop here" comment without
    an exit, destructive git, a `shift N` (N >= 2) without an arity guard),
    C9 argument pass-through in a user-invocable skill fence (`$@`, `$1`,
    `$ARGUMENTS`), C10 comment or waiver that changes the command (after a
    `\` continuation, inside an open quote).
    Run by /release as a pre-commit gate (Step 4.8), and also by CI
    (.github/workflows/smoke.yml, job `skill-lint`) on every push/PR to master —
    same invocation, same exit contract. Not user-invoked directly; run manually
    via: bash skills/skill-lint/check-skill-bash.sh [FILE...]
user-invocable: false
---

# skill-lint

Static analysis over fenced ```bash blocks in `skills/**/*.md`,
`agents/**/*.md`, and `AGENTS.md`. Governing spec: `specs/core/SPEC-021-skill-bash-lint-gate.md`.

## Usage

    bash skills/skill-lint/check-skill-bash.sh              # no-arg: full repo scan
    bash skills/skill-lint/check-skill-bash.sh FILE.md ...  # explicit file list
    bash skills/skill-lint/check-skill-bash.sh --json       # machine-readable
    bash skills/skill-lint/check-skill-bash.sh --root DIR   # override discovery root

Exit codes: 0 clean, 1 unwaived findings, 64 usage error.

## Checks

| ID | Defect class | Remedy |
|----|--------------|--------|
| C1 | Variable used in one bash block, defined only in another (blocks run as separate shells) | Re-resolve the variable in the using block |
| C2 | History-expansion-hazardous bang sequences / HTML-comment openers in heredocs and quoted strings (zsh mangles them) | Author the content via the Write tool, or build the char as chr(33) |
| C3 | Unquoted glob that aborts the block under zsh when it matches nothing | Iterate via find -maxdepth 1 -name, or guard existence |
| C4 | Command substitution capturing sqlite3 with a leading inline PRAGMA assignment (emits a value row on sqlite >= 3.51.2) | sqlite3 -cmd ".timeout N", or drop the inline PRAGMA |
| C5 | A `PDH=$(` line that is not byte-identical (after leading-whitespace strip) to SPEC-002's canonical bootstrap stanza | Copy the stanza verbatim from SPEC-002 "Locating `plugin-dir.sh` itself" |
| C6 | `$MROOT`, `$WTROOT`, `$MEMDB`, `$PLUGIN_DIR`, `$PDH` or `$EXT_DIR` read in a block before the first assignment of that name in the same block (every block is a separate shell, so the read is empty and `MEMDB` becomes `/.claude/memory/memory.db`) | Assign in this order inside the block: `_gc`/`MROOT`, then `WTROOT`, then `MEMDB`, then `USE_DB` |
| C7 | A bash-4/GNU-only construct in the code of a ```bash/```sh/```shell fence, or in a shipped `.sh` under `skills/` or `agents/`: `declare -A`, `mapfile`/`readarray`, `local -n`/`declare -n`, `${x,,}`, `${x^^}`, a `[-1]` array subscript, `grep -P`, a bare `sed -i` (no suffix), `find … -printf`, `touch -d`, `readlink -f`. The SPEC-002 PDH stanza and `skills/skill-lint/fixtures/**` are exempt; `sort -V` and `xargs -r` are deliberately not flagged | Port the construct (parallel arrays, `while IFS= read -r`, `tr`, `grep -E`, `sed -i.bak` + `rm`, `tests/lib/mtimes.sh`, stat) — see CDT-285 |
| C8 | An idiom hazard in the code of a fence, in seven sub-rules: (a) `grep -c` / `rg -c` followed by `\|\| echo 0` (no match prints `0` and exits 1, so the value is `0` newline `0`); (b) `$$` in a word that holds `TMPDIR` or `/tmp` (a predictable temp path, and a new PID in every Bash-tool call); (c) a bare `/tmp/` path; (d) a brace inside a `${VAR:-...}` default (`${X:-{}}` ends at the first `}`); (e) a `# Stop here` comment whose next command is not `exit` or `return`; (f) `git branch -D`, `reset --hard`, `clean -f`, `push --force` or `--delete`; (g) a top-level `shift N` (N >= 2) with no arity guard (`need_arg`, `require_value`, a `$#` comparison, a `[ -z "${2:-}" ]`/`case "${2:-}"` value test, or `shift N \|\|`) on the same or one of the eight previous lines — a value-flag loop spins forever on a trailing value-less flag (function bodies are exempt) | (a) `n=$(grep -c . "$f" \|\| true); n=${n:-0}`; (b) `mktemp` or `mktemp -d`; (c) `"${TMPDIR:-/tmp}/..."` or `mktemp`; (d) `DEF='{}'` then `${X:-$DEF}`; (e) add `exit N`; (f) `skills/lib/git-safety.sh`, or a `# lint-ok: C8` waiver with the reason; (g) `need_arg` before the shift |
| C9 | Argument pass-through in a user-invocable skill fence (unflagged `skills/<name>/SKILL.md` only): (a) `$@`, `$*`, `$#`, `$1`-`$9`, `${1}` or `${@:2}` read at the top level of a fence that has not run `set --` (a function body has its own arguments); (b) an unquoted `$ARGUMENTS`, or `$ARGUMENTS` in an unquoted heredoc | Read the text through a quoted heredoc inside a function (`read_args() { cat <<'__A__'` … `__A__ }`, then `ARGS=$(read_args)` — bash 3.2 misparses a heredoc inside `$()`), then `set -f; set -- $ARGS; set +f` (see `skills/handoff/SKILL.md` Step 1) |
| C10 | A `\` followed by blanks (an escaped space, not a continuation); a `#` comment line right after a `\` continuation; `# lint-ok:` inside an open quote; a `#` that starts a word inside an open quote while a `sqlite3` command runs | Put the comment or waiver on its own line above the command, or remove the need for it (assign the variable in the block) |

C6, C7, C8, C9 and C10 run in `fence-state.awk` (bash + awk only). `check-skill-bash.sh` runs
`lint.py` first, then `fence-state.awk` over the same file set, then a third C7-only pass over
every `.sh` under `skills/` and `agents/` (one file = one fence for the parser),
and prints one merged report: finding
lines, one `N findings, M waived` summary, one `--json` array and one exit code. If the awk
engine fails, the run exits 1 — it never reads as clean. C6 reports the first read of each
name per block and only when that block assigns the name later; a block that never assigns the
name is C1's job. Reads in comments, in single quotes and in quoted heredoc bodies are not reads.
C10 does not scan heredoc bodies. C7 and C8 read the code part of a line: text in comments, in
single or double quotes and in heredoc bodies is not a construct — a quoted python
`lines[-1]` is not a bash subscript. C7 and C8 can be waived like C1-C5; a real hit is fixed,
not waived (the live tree holds no C7 or C8 finding, waived or not). C9 reads only
an unflagged `skills/<name>/SKILL.md` (a `user-invocable: false` skill, a sub-doc,
`agents/` and `AGENTS.md` are silent): a Bash-tool fence has no positional arguments,
and a skill receives the user's text only as the text that trails its invocation.

`fence-scan.awk` is the one awk fence parser: `fence-state.awk` and the fence-exec harness
(`tools/fence-exec/`) both run on it, and `scan-set.sh` is the one no-argument file list for
`check-skill-bash.sh` and the harness. Do not write a second fence-opener match in an engine.

C5 reads its canonical text from `specs/core/SPEC-002-plugin-infrastructure.md` at
runtime, anchored on that section heading — SPEC-002 holds more than one fenced bash
block, so a "first block in the file" anchor would compare every emission against the
wrong text and still exit 0. If the canonical block cannot be located or parsed while a
`PDH=$(` line exists in the scan set, the run exits non-zero with `error: [C5] canonical
stanza not resolvable — …` on stderr. That error is unwaivable by design: a waiver there
would re-hide the vacuity the guard exists to expose. `skills/plugin-dir.sh` (cannot
bootstrap itself) and `skills/plugin-dir-test.sh` (holds no stanza copy at all — it
extracts the canonical text from SPEC-002 at runtime, per CDT-232; the exclusion is
retained as a no-op) are exempt.

## Waivers

Add `# lint-ok: C3` (comma-separate multiple IDs) on the offending line or the
line directly above it. Waived findings are counted in the summary line — never
silent. Waive only after confirming the flagged line is genuinely safe.

A waiver must never sit where it changes the command:

- After a `\` continuation the waiver ends the command. Put it on its own comment line above
  the command, or remove the finding at its source.
- Inside an open quote, for example a multi-line `sqlite3` SQL string, the waiver becomes part
  of the string. Fix the cause instead: assign the variable in the block so the finding goes away.
- C10 cannot be waived at all. A waiver there would hide the defect it reports.

## Bite-tests

    bash skills/skill-lint/test.sh

Fixtures under `fixtures/` include one defect fixture per check class and a clean
fixture; the harness asserts each defect produces exit 1 naming its check-id.
