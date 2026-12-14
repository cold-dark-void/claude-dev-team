# SPEC-010: Code Review & Release

**Status**: ACTIVE
**Category**: core
**Created**: 2026-03-22

**Covers**: `skills/review-and-commit/SKILL.md`, `skills/release/SKILL.md`, `skills/release/check-staged-paths.sh`, `skills/release/check-ship-history.sh`, `skills/release/lead-summary.sh`, `skills/release/check-bump-class.sh`, `skills/release/gen-supported-versions.sh`, `skills/release/install-git-hooks.sh`, `skills/release/step0.sh`, `skills/release/ship-start.sh`, `skills/release/push-release.sh`, `skills/release/check-master-tagged.sh`, `skills/release/test-master-tagged.sh`, `skills/release/test.sh`, `skills/release/test-bump-class.sh`, `skills/release/test-ship-history.sh`, `skills/release/test-step0.sh`, `skills/release/test-ship-steps.sh`, `githooks/pre-commit`, `githooks/pre-push`, `skills/docs-drift/SKILL.md`, `skills/docs-drift/check.py`, `skills/docs-drift/check-docs-drift.sh`, `skills/docs-drift/test.sh`, `install-test.sh`

## Overview

Quality gates and shipping. The review-and-commit skill delegates to the adversarial council engine (SPEC-013) in `diff-mode`, loading 5 specialist flavor presets with confidence scoring to filter false positives and block commits on critical issues. The release skill bumps the version surfaces (`plugin.json`, `CHANGELOG.md`, and the root `package.json`), auto-generates changelog from git history, commits, tags, and pushes.

**Depends on**: SPEC-013 (Adversarial Council Tribunal) — `/review-and-commit` is a thin wrapper over the council engine. See SPEC-013 sections "Engine Architecture", "Phase 4 Prosecution & Defense", "Phase 5 Judgment", "Phase 6 Report & Persistence" for the contract this spec relies on.

## MUST

### Code Review (review-and-commit)
- MUST delegate to the council engine (SPEC-013) with `preset: diff-mode` — review-and-commit is a thin wrapper, not a parallel pipeline
- MUST invoke that delegation as `/council --diff --tier full`. The review-and-commit preflight passes `--tier full`. Optional `--impact` and host SAST are pre-steps. The commit gate is a post-step.
- MUST render the user-facing review from `skills/council/templates/legacy-review.md` only. `/council --diff` uses that same template. A second copy of those headings in `skills/review-and-commit/SKILL.md` is a defect.
- MUST NOT maintain an adversarial review pipeline independent of the council engine (prevents drift from SPEC-013)
- MUST load the 5 specialists as flavor presets from `skills/council/flavors/`: Logic & Correctness, Security & PII, Compliance (AGENTS.md/CLAUDE.md rules), Design & Quality, Simplification
- MUST configure the `diff-mode` preset so the engine emits the `finding[]` output shape declared in SPEC-013 Output Shapes, satisfying these preset requirements:
  - Findings match the `finding[]` schema: `[{file, line, severity, category, description, suggestion, confidence, tool_use_id}]`
  - Findings scored on 0-100 confidence scale; findings below 80 discarded at emission
  - Severity taxonomy fixed as: critical | warning | nitpick
  - No hedging language in output ("maybe", "consider", "you might want to")
  - Every issue cites a specific `file:line`
  - Every issue carries a concrete fix, not vague advice
- MUST NOT invoke the council engine's feedback-memory path (Phase 7) — diff findings are not fabrications
- Engine invariants (blind investigators, evidence-or-silence, tool_use_id citations, judge-can't-run-tools) apply to diff-mode findings exactly as they apply to session-mode verdicts
- MUST block commit if ANY critical issue or compliance violation exists in the engine verdict
- MUST grep changed file paths against MUST requirements in `specs/` to detect spec misalignment (diff-mode preset responsibility, invoked during diff-mode intake, producing an applicable-specs artifact bundle fed into Phase 1)
- MUST support optional file path argument to save review report; the engine still writes the canonical `.claude/council/<YYYY-MM-DD>-<slug>.md` report, and `/review-and-commit` copies that canonical file to the user-supplied path after the engine returns

### Release
- MUST update every version surface per SPEC-002: CHANGELOG.md changelog heading, plugin.json version, and the root package.json version — never skip one (CDT-827)
- MUST carry a manual-copy fallback for classifier refusals (CDT-608): when a Step 3 version-surface edit (`CHANGELOG.md`, `.claude-plugin/plugin.json`, or `package.json`) is refused by the host auto-mode classifier despite the scoped allows seeded by `/setup orchestration` (SPEC-005), the step prints the documented fallback — write the content to a scratch file under `"${TMPDIR:-/tmp}/"` via Bash, then `cp`/`mv` it into place — completes the release, and records the refusal in the release output. The fallback MUST NOT direct a runtime write to `.claude/settings.local.json`, and MUST NOT retry the refused edit more than once before falling back
- MUST NOT reintroduce or require a `marketplace.json` `plugins[].version` field (channels pin via git refs)
- MUST verify version strings are semantically identical across all three version surfaces before committing (Step 4.15, `skills/release/check-version-surfaces.sh`)
- MUST NOT proceed if no commits exist since last tag ("Nothing to release"). When no tag is reachable from `HEAD` (tagless or shallow clone), the release is a first release: use the full history, never an empty range
- MUST auto-detect the version bump by the AGENTS.md versioning rule: minor when the release adds a new command surface or changes a default behavior; else patch. New opt-in flags with unchanged defaults are patch. A `feat:` subject alone MUST NOT force minor
- MUST support explicit version: `/release [patch|minor|major|vX.Y.Z]`
- MUST auto-generate changelog from git log (never ask user for description)
- MUST exclude `chore: release` commits from changelog generation
- MUST group related commits into single changelog bullets (not one line per commit)
- MUST add new changelog section at the top of the changelog in `CHANGELOG.md` (repo root), directly under the file header. The README MUST NOT carry changelog entries — only a pointer to `CHANGELOG.md`.
- MUST, when invoked with an **explicit** version `X.Y.Z` / `vX.Y.Z`, if `CHANGELOG.md` already contains a top-level heading `### vX.Y.Z` or `### X.Y.Z` with a non-empty body (at least one non-empty line under it before the next `### ` heading): **skip** changelog generation (Step 2) and **skip** prepending a new section (Step 3a); verify the existing section and proceed to version-pair sync of `plugin.json` if needed. MUST NOT create a duplicate heading for that version. If the heading exists but the body is empty, treat as missing and generate as usual. If the version was auto-detected or a bump keyword (`patch`/`minor`/`major`), never skip — always generate. Cross-ref: SPEC-023 train M5c pre-writes this heading; the train invokes `/release` with the explicit assigned version (**skip-if-present**).
- MUST run the managed-include drift-gate before committing/tagging a release: `bash skills/agent-memory/sync-includes-check.sh check`. If it exits non-zero, a managed `<!-- include: -->` region has drifted from its canonical partial — MUST NOT commit or tag; fix the drift (re-expand the region to match the partial) and re-run until it exits 0. Currently single-sourced regions: the agent-memory protocol expanded across the 7 agents (`skills/agent-memory/protocol.md`), and the shared tech-lead tiered-cortex load block in `/debug` and `/refactor` Step 0 (`skills/agent-memory/cortex-load.md`).
- The drift-gate covers only managed-include regions (markers present). It does NOT cross-check AGENTS.md against the emitted consumer template — those are intentionally distinct documents (SPEC-005), with no managed-include relationship.
- **Step 4.7 — Hook-template gate (CDT-54 / CDT-46-C8).** Historical dual-copy Step 4.7 (`check-hook-templates.sh` requiring byte-identity between package-tracked live `.claude/hooks/*.sh` and init-orch templates) is **retired or reduced**. After CDT-54: hook bodies SoT = `skills/init-orchestration` templates only (SPEC-002/SPEC-005); live hooks are generated+gitignored. `/release` MUST NOT hard-fail solely because package-tracked live hooks are absent. Any residual Step 4.7 check MUST be template-internal only (e.g. extractability / hygiene of fenced bodies) and MUST NOT require dual-copy live files. The reduced gate is this MUST. CDT-54 Task 2 has landed. Do not treat the dual-copy check as open work. Since CDT-502 the gate is shellcheck-strict when shellcheck is present (findings fail; absent → fail-open note): contract in SPEC-030 R33, CI hosting in SPEC-030 R34.
- **Step 4.6 — Council template-variable drift-check.** `/release` MUST run `skills/council/check-template-vars.sh`. A non-zero exit MUST block commit and tag. The variable contract stays in SPEC-013. This bullet is the release-hosting pointer only.
- **Step 4.12 — PDH stanza harness.** `/release` MUST run `bash skills/plugin-dir-test.sh`. A non-zero exit MUST block commit and tag. The stanza contract stays in SPEC-002. This bullet is the release-hosting pointer only.
- **Step 4.13 — All-suites gate (WP 1-01, CDT-269; CDT-534).** `/release` MUST run `bash tools/run-all-tests.sh --jobs 8` as Step 4.13, after Step 4.12, in the release checkout. A non-zero exit MUST block commit and tag (same contract as Step 4.10). Runner, quarantine, suite-hygiene and jobs-pool contract: SPEC-030 R1–R17, R36–R38. This bullet is the release-hosting pointer only; MUST NOT restate the runner contract here.

### Staged-path hard gate (CDT-189)

Fail-closed gate so foreign index noise cannot ride the folded release commit. **Single SoT:** this subsection + `skills/release/SKILL.md` Step 5 wiring. MUST NOT dual-write a second contract home (CDT-187 may pre-warn only; ship-history one-commit policy lives in the **Ship-history cleanliness** subsection below — this gate does not reimplement it).

- **S1 — Deterministic checker CLI.** MUST ship `skills/release/check-staged-paths.sh` as pure-subprocess bash (no LLM, no network). Invocable from any cwd when run inside a git work tree. Exit codes: `0` = staged ⊆ allowed; `1` = policy fail (foreign staged path(s)); `64` = usage error (missing args / invalid flag / not a git repo as applicable).
- **S2 — Allowed set.** `allowed = {CHANGELOG.md, .claude-plugin/plugin.json, package.json} ∪ intended ∪ allow-extra` where `intended` and `allow-extra` are exact repo-relative path strings supplied by the caller. The checker strips every leading `./` from each caller path before comparison; no other normalization. The version surfaces (CDT-827) are always in `allowed` even if omitted from CLI args (AC-3).
- **S3 — Staged set.** MUST read **only** `git diff --cached --name-only -z` (NUL-separated, so `core.quotePath` never quotes a path with spaces or non-ASCII bytes). MUST NOT consult unstaged working tree or untracked files for pass/fail (AC-6).
- **S4 — Gate predicate.** Pass iff every staged path is an exact string match in `allowed`. No globs, no directory prefix expansion, no recursive dir membership. Empty staged set → pass (caller may still fail later for "nothing to release"; out of this gate's scope).
- **S5 — Fail message (AC-1, AC-10).** On policy fail print a header that names the **staged-path hard gate**, list **every** foreign staged path (one per line), and state that commit/tag/push MUST NOT proceed. MUST NOT `git reset` / unstage / modify the index (AC-7).
- **S6 — CLI shape.**
  ```
  check-staged-paths.sh --intended PATH [PATH...] [--allow-extra PATH...]
  ```
  `--intended` flag required (zero additional product paths allowed so pair-only release works). `--allow-extra` optional, zero or more. Unknown flags / missing `--intended` → exit 64.
- **S7 — Release wiring.** MUST be invoked from `/release` Step 5 **after** intentional `git add` of the version surfaces + intended product paths, **before** `git commit`. Skill builds `--intended` from the same path list it just staged (ticket product files; the version surfaces may be omitted from the flag because always-allowed). Multi-ticket only: pass `--allow-extra` for additional paths. Non-zero exit → **Do NOT commit or tag or push**. A service-only release (CDT-628-C1) passes the staged service-directory paths (for example `control-plane/VERSION`) in `--intended` exactly like any product path — the checker's exact-strings predicate (S2/S4) is unchanged by the service carve-out, so an undeclared service path still fails and the gate never grows directory or glob membership.
- **S8 — Tests.** MUST land `skills/release/test.sh` covering: pair+allowed OK; pair+foreign FAIL; allow-extra OK; unstaged dirty OK for this gate; usage (missing `--intended` → 64) — in a temp git repo (never mutate the live index as the test subject).
- **S9 — MUST NOT.** Auto-unstage; treat unstaged dirty as fail; allow directory/glob intended entries; invent allowlist from `git status` dirty set; reimplement ship-history one-commit policy (CDT-188 H1–H12) or orchestrate pre-check (CDT-187).

### Bump-class gate (new Surface)

Fail-closed: a newly added user-invocable `skills/<name>/SKILL.md` (frontmatter
carrying no `user-invocable: false` line) is a new user-facing Surface and MUST
ship as **minor or major**, never patch (AGENTS.md versioning). This is the
1.7.37 class of defect (`/audit` tagged as a patch). CDT-708 retired
`commands/*.md`; every Surface is now a user-invocable skill.

- **B1 — Deterministic checker CLI.** MUST ship `skills/release/check-bump-class.sh` as pure-subprocess bash (no LLM, no network). Exit codes: `0` = ok (B7 pass, and either no new Surface or bump is minor/major); `1` = a new Surface with patch / unchanged / unreadable version, or a minor/major bump whose SECURITY.md table fails B7; `64` = usage / not a git repo. Modes: default = worktree+index+untracked vs `HEAD` (or `--against REF`); `--cached` = index vs HEAD (pre-commit) — the added set and the new `plugin.json` version both come from the index (`git show :.claude-plugin/plugin.json`), never from the worktree; `--commit REV` = that commit vs its parent (CI); `--range BASE..TIP` = `--commit` for each commit of `git rev-list --no-merges --reverse BASE..TIP`, exit `1` if any commit fails, exit `0` on an empty range (CI).
- **B2 — Predicate.** Collect added paths that are user-invocable `skills/<name>/SKILL.md` files — frontmatter carrying no `user-invocable: false` line (CDT-708 design call (b): the new-Surface shape is a new unflagged skill; `commands/` is retired, a skill flagged `user-invocable: false` is an internal engine, and any other path under `skills/<name>/` — sub-docs, deeper nesting — is not a Surface). The predicate is the shared `skills/release/detect-surfaces.sh` helper (SPEC-041 AC8): `--against REF` (worktree diff + untracked), `--cached [REF]`, `--commit REV`. Diff with rename detection off (`--no-renames --diff-filter=A`), so a rename onto the Surface shape counts as added. The B7 SECURITY.md pre-gate MUST run before this predicate — `If the set is empty → pass` holds only after B7 passes, so an early return on the empty set MUST NOT skip the pre-gate. Else read `plugin.json` `"version"` at the old ref and the new tree; classify the pair as `major` / `minor` / `patch` / `none` / `invalid`. Pass iff class ∈ {`minor`, `major`}. A version MAY carry a semver pre-release or build suffix (`X.Y.Z-pre.N`, `X.Y.Z+b`): classify on the `X.Y.Z` core. When the cores are equal and the strings differ, the class is the line class of the core (`X.0.0` → `major`, `X.Y.0` → `minor`, else `patch`); a release → pre-release of the same core is `invalid`. Edits or deletes of existing surfaces MUST NOT trip the gate.
- **B3 — Fail message.** On policy fail print `bump-class:`, list every new Surface path, print `old -> new (class)`, cite AGENTS.md, and state commit/tag/push MUST NOT proceed. MUST NOT mutate the index.
- **B4 — Wiring.** `/release` Step 4.11 MUST run the checker and hard-stop on non-zero. `githooks/pre-commit` MUST run `--cached` when the branch is `master` or `main` (no-op on feature branches). CI on push/PR to master MUST run the fixture suite and `--range` over the event range, with a full-history checkout (`fetch-depth: 0`): pull request → `base.sha..head.sha`; push → `before..after`; an all-zero `before` → `origin/master..after`; a `before` that does not resolve (force push) → `after^..after` plus a workflow warning. `/release` Step 0.6 MUST set `core.hooksPath=githooks` when `githooks/pre-commit` exists. Before it sets the value, the installer MUST print a warning on stderr, and then still install, when `core.hooksPath` already has another value or the common `hooks/` dir holds a hook that is not a `*.sample` file (those hooks stop running).
- **B5 — Tests.** MUST ship `skills/release/test-bump-class.sh` in temp repos: new unflagged `skills/<name>/SKILL.md` + patch → 1; + minor/major → 0; a new `skills/<name>/SKILL.md` flagged `user-invocable: false` → 0 (no Surface); edit existing + patch → 0; `--commit` and `--cached` variants; usage → 64; B7 fixtures — minor/major bump with a stale, missing, or unstaged SECURITY.md table → 1, regenerated → 0.
- **B6 — MUST NOT.** Enforce on feature branches; treat a flagged skill (frontmatter `user-invocable: false`) or a non-`SKILL.md` path under `skills/<name>/` as a Surface; allow a feature-line `/release patch` to add a new Surface (new Surface always minor/major).
- **B7 — SECURITY.md supported-versions pre-gate (minor-bump regen).** On a class of `minor` or `major` the checker MUST also verify the `SECURITY.md` supported-versions table tracks the new core minor, reading the same snapshot as the version: index for `--cached` (an unstaged `SECURITY.md` therefore fails closed), commit tree for `--commit`, worktree file otherwise. Fail closed: missing file, no parseable `| X.Y.x | Yes |` row, or a row minor ≠ the new core minor → exit `1` with a `bump-class:` message naming `gen-supported-versions.sh --write` (SKILL.md Step 3d). The pre-gate MUST run before the Surface predicate, so a stale table fails even with no new command files. A `patch`, `none`, or `invalid` class MUST NOT trip the gate.

### Ship-history cleanliness gate (CDT-188)

Fail-closed **one-commit-per-tag** policy for the ship window. **Single SoT for the dirty predicate:** this subsection. Callers (`skills/release/SKILL.md`, `skills/orchestrate/SKILL.md` Step 11/12, `skills/autopilot/end-state.md`) **cite** these H-clauses — MUST NOT fork a second predicate definition. CDT-189 owns index allowlist only; CDT-187 pre-warn only — neither reimplements H1–H12.

**Ship window W.** Per **ship invocation** (not a mega-squash of concurrent tickets). W = commits **and** annotated/lightweight tags whose targets are strictly after `ship-start` tip — the SHA recorded at the first release/squash action of this ship (interactive squash-commit, end-state squash-stage, or `/release` entry). Callers pass `--since <ship-start-sha>`. Empty W (no tags after since) with clean ancestry → pass (nothing shipped in W yet). Release-train multi-version is OK when **each** tag in W has exactly one fold commit (AC-4 train carve-out).

**Dirty classes (D1–D4).** History is **dirty** iff any of:
- **D1 — multi-commit-per-tag.** For any release tag `vX.Y.Z` (or `X.Y.Z`) whose target is in W: more than one non-merge commit lies in the half-open range `(prev_release_tag, this_tag]` where `prev_release_tag` is the nearest older `v*` tag ancestor (or `ship-start` if none). Equivalent: commits-per-tag ≠ 1 for any tag in W.
- **D2 — subject / CHANGELOG mismatch.** For each tag `vX.Y.Z` in W: the sole fold commit's subject must match `^(feat|fix): v?X\.Y\.Z — ` and the summary after the em-dash MUST equal the **lead bullet text** of the matching `### vX.Y.Z` / `### X.Y.Z` section in `CHANGELOG.md` at that commit (strip leading `- ` / `**` / trailing ` — …` detail; compare bold lead if present). Missing CHANGELOG section or empty body → dirty. Lead extraction MUST go through `skills/release/lead-summary.sh` (CDT-533, R4). `check-ship-history.sh` MUST invoke that CLI and MUST NOT keep a second copy of the lead normalizer.
- **D3 — repair-class commits in W.** Any non-merge commit in W whose subject matches repair patterns: `^fixup!`, `^squash!`, `^WIP\b`, `^wip\b`, `^temp\b`, `^TMP\b`, `^chore:\s*repair\b`, `^chore:\s*retag\b`, or a second `feat:|fix:` release-shaped subject for a version already tagged in W (interactive double-commit hazard: squash delivery commit + later `/release` fold for the same version).
- **D4 — tag retarget.** The checker reads release tags by full refname under `refs/tags/`. A branch or a remote-tracking branch with a release-tag name has no effect. Dirty iff any of: (a) **remote half** — a release tag in W has a local remote-tracking tag ref `refs/remotes/origin/tags/<name>` (no network) that peels to a different commit than the local tag; skipped when that ref is absent (not dirty solely for offline). This half applies only to a clone whose fetch configuration mirrors tags into `refs/remotes/origin/tags/`; git's default tag-fetch writes directly to `refs/tags/`, so most clones never populate that namespace and the half is a no-op there; (b) **snapshot half** — with `--tag-snapshot FILE` (H2), a release tag listed in FILE still exists locally but peels to a different commit (a retarget during this ship); (c) **expected half** — `--expect-tag TAG=SHA` is given and `git rev-parse <tag>^{commit}` ≠ SHA. The checker MUST NOT read tag reflogs (tags have no reflog under the default `core.logAllRefUpdates`).

**Clean** ⇔ none of D1–D4 in W. End-state invariant (AC-4): N release tags in W → N fold commits; each subject matches its CHANGELOG lead.

- **H1 — Deterministic checker CLI.** MUST ship `skills/release/check-ship-history.sh` as pure-subprocess bash (no LLM, no network, no ref mutation). Invocable from any cwd inside a git work tree. Exit codes: `0` = clean; `1` = dirty (one or more of D1–D4); `64` = usage / not a git repo / unresolvable `--since` / tag list failure.
- **H2 — CLI shape.**
  ```
  check-ship-history.sh --since <ship-start-sha> [--changelog PATH] [--expect-tag TAG=SHA ...] [--tag-snapshot FILE]
  ```
  `--since` required (full or abbrev SHA; MUST resolve via `git rev-parse`). `--changelog` defaults to `CHANGELOG.md` at repo root. `--expect-tag` optional, repeatable, for D4 local expected targets. `--tag-snapshot` optional, for the D4 snapshot half: FILE is the tag snapshot that `skills/release/ship-start.sh` writes at `/release` Step 0.5, one `<refname><TAB><peeled-commit-sha>` line per tag. A missing or unreadable FILE → exit 64. Unknown flags / missing `--since` → exit 64.
- **H3 — Evidence output (dirty).** On exit 1 print a header that includes the exact token `history dirty — rewrite needed`, then list every finding as one line: `D<n>: <short evidence>` (tag name, SHAs, subject, expected lead). MUST print enough for a human to plan a rewrite; MUST NOT auto-rewrite, force-push, delete tags, or reset.
- **H4 — Clean output.** On exit 0 print one summary line: tag count in W and `clean` (or equivalent). No force-push advice on clean.
- **H5 — Proactive gate (AC-1, AC-5).** Callers MUST run the checker **before** claiming ship success — specifically before Linear/backlog **Done**, before printing `Orchestration complete`, and before any success claim that a release is shipped. MUST NOT wait for a human to say "squash commits!". Prefer run **after** the fold commit is created and **before** `git tag` + `git push` when the commit is still local (linearize-before-tag); when tags/commits are already pushed, still run — dirty → halt path (H7/H8), never silent repair.
- **H6 — Release wiring.** `/release` MUST:
  1. Record `ship-start=$(git rev-parse HEAD)` at skill entry (before any commit), or accept an ambient `SHIP_START_SHA` when the caller (end-state / train / orchestrate) already opened W.
  2. Before `git commit` in Step 5: run `lead-summary.sh --cached VERSION` to get the lead, build the subject `<feat|fix>: vX.Y.Z — <lead>` (the operator picks only `feat:` / `fix:` and the version), then `lead-summary.sh --check --cached VERSION SUBJECT`. Non-zero → do not commit, tag, or push. Print the helper output as-is (includes the expected subject).
  3. Run `check-ship-history.sh` after the Step 5 fold commit. Run it before `git tag`. If the history is dirty, halt. Do not tag.
  4. After Step 6 tag (local) and **before** treating the release as done: run `check-ship-history.sh --since <ship-start>` (include the new tag). Non-zero → **Do NOT** claim success; follow H7/H8. Prefer not pushing tags until clean; if push already happened, still halt Done claims.
- **H7 — Interactive rewrite path (AC-2).** When dirty and the session is **not** autopilot: print dirty evidence (H3); propose a rewrite plan (which commits to fold, which tags to move); **require explicit user confirm** before any `git rebase` / `git commit --amend` / tag delete+recreate / `git push --force-with-lease`. On decline or no answer → halt; leave refs unchanged. MUST NOT force-push without that confirm.
- **H8 — Autopilot halt path (AC-3).** When dirty and autopilot is on: MUST NOT silent force-push, amend, or retag. MUST halt with the exact phrase `history dirty — rewrite needed` plus H3 evidence. MUST NOT set Linear/backlog Done, MUST NOT print Orchestration complete / ship success. Resume only after human confirms a rewrite (interactive H7) or history becomes clean.
- **H9 — End-state / orchestrate cite-not-fork (AC-6).** `skills/autopilot/end-state.md` and `skills/orchestrate/SKILL.md` Step 11 (ship) / Step 12 (wrap-up complete banner) MUST invoke or require a clean `check-ship-history.sh` result for any master-land / `/release` success path, citing SPEC-010 H1–H12. MUST NOT restate D1–D4 logic in those files. Step 12 MUST NOT print `Orchestration complete` on dirty (AC-7).
- **H10 — Linearize preference.** When dirty is detected **before** tag+push, callers SHOULD fold/linearize first (interactive confirm or human-driven), then re-run the checker to green, then tag+push. Post-push dirty piles → H7/H8 halt only (no silent force).
- **H11 — Tests.** MUST extend `skills/release/test.sh` (or a dedicated `skills/release/test-ship-history.sh` invoked from it) with temp-repo fixtures: clean 1-tag/1-commit → 0; D1 multi-commit under one tag → 1 + `history dirty — rewrite needed`; D2 subject≠CHANGELOG lead → 1; D3 fixup/WIP/double release-shaped → 1; D4 mismatched `--expect-tag` → 1; missing `--since` → 64; train-shaped two tags each with one commit → 0. Never mutate the live repo as the test subject. CDT-533: `lead-summary.sh` VERSION / `--check` / `--cached` / `--from-commit` fixtures live in `test-ship-history.sh`; Step 5 SKILL.md wiring greps live in `test.sh`; `push-release.sh` pre-push D2 fixtures live in `test-ship-steps.sh`.
- **H12 — MUST NOT (scope).** Rewrite outside W; mega-squash concurrent tickets into one fold when they have distinct tags; reimplement CDT-189 staged-path allowlist; reimplement CDT-187 orchestrate pre-check; silent force-push under autopilot; claim Done/complete on partial or dirty history; dual-write a second dirty-predicate home outside this subsection.
- Land-no-release (`--autopilot=master`, SPEC-033 M2) does not create a release tag. H1–H12 apply to a `/release` ship window. An untagged land-no-release commit is not a dirty finding. Since CDT-597 that commit lands on a registered `land/<ticket>` branch (the release-train queue, SPEC-023), so the default-branch tip stays tag-equal at every pushed state — `githooks/pre-push` + `skills/release/check-master-tagged.sh` enforce it. AGENTS.md scopes "master moves only at seal / `/release`" to epic children.

### Release step scripts

Deterministic, pure-subprocess CLIs for three individual `/release` steps.
Each MUST stay bash-only (no LLM, no network) and MUST NOT mutate refs
beyond its own documented job.

- **R1 — `step0.sh` (Step 0 epic release=end guard).** Exit `0`: ok, or
  skipped — no ticket/epic ref resolves, the resolved ref fails the
  charset gate, or no `$MROOT/.claude/epics` directory exists. Exit `64`:
  usage, detached `HEAD`, not a git repository, or the release=end guard
  itself failed. Exit `69`: `jq` is missing AND an epics directory exists.
  REF resolution order (first non-empty wins): `RELEASE_TICKET` env, else
  `EPIC_RELEASE_END` env, else `EPIC_ID` env, else the branch
  (`feat/epic-<ID>` → `<ID>`; `feat/<ID>` → `<ID>`; `master`/`main` → none)
  or the worktree basename. An empty REF, or one that fails the charset
  gate `^[A-Za-z0-9_-]+$`, skips (exit `0`) before the epics-dir check
  ever runs. The epics-dir check runs before the `jq` check: a missing
  `$MROOT/.claude/epics` skips (exit `0`) without ever testing for `jq`.
- **R2 — `ship-start.sh` (Step 0.5 tag snapshot).** Default mode prints
  exactly three lines — `SHIP_START=<40hex>`, `TAG_SNAPSHOT=<abs path>`,
  `LAST_TAG=<tag or empty>` — and writes the tag table to
  `TAG_SNAPSHOT`. Snapshot path:
  `$(git rev-parse --absolute-git-dir)/dev-team-release/tags-<40hex-ship-start-sha>.tsv`.
  `--path SHA` prints that path for `SHA` and writes nothing. `--list`
  prints the same `<refname><TAB><peeled-commit-sha>` tag table to
  stdout and writes nothing — the sole source both default mode and
  `check-ship-history.sh` use, so the peeling rule (full refname under
  `refs/tags/`; a same-named branch has no effect) lives in exactly one
  place. `--clear` deletes every `tags-*.tsv` snapshot under this
  worktree's git dir. Each new default-mode write sweeps every other
  stale `tags-*.tsv` in the same directory, leaving only the current
  ship's file. `/release` MUST run `--clear` on any halt from Step 0.5
  onward, except a post-push dirty halt at Step 6, which keeps the
  snapshot for diagnosis. Exit `0` ok; `64` usage / not a git repository /
  unborn `HEAD` / an unresolvable ambient `SHIP_START_SHA`.
- **R3 — `push-release.sh` (Step 6 push).** Pushes with exactly
  `git push --atomic --no-follow-tags <remote> refs/heads/<br> refs/tags/<tag>`
  — one atomic call for the branch and the tag together, so a rejected
  push changes nothing on the remote. Preconditions, each exit `64`: not
  a git repository; detached `HEAD`; `--tag` does not match
  `^v[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`; the tag does not
  resolve under `refs/tags/`; the tag's commit is not `HEAD` (the tag
  MUST be at `HEAD` before this script runs). After the tag-at-HEAD
  precondition and before `git push`, MUST run D2 for that tag:
  `lead-summary.sh --check --from-commit <tag-sha> VERSION SUBJECT`
  where SUBJECT is `git log -1 --format=%s` of the tag commit and
  VERSION is the tag's X.Y.Z. Mismatch or empty lead → exit `1`, do not
  push, remote unchanged, output contains `D2:` and the expected
  subject. `--print` skips this D2 check and still pushes nothing.
  On a push failure (exit `1`) `--atomic` leaves the remote unchanged
  and the script prints the exact command to run by hand on stderr.
  `--print` prints that same shell-quoted command to stdout and pushes
  nothing (exit `0`).
- **R4 — `lead-summary.sh` (D2 lead + pre-commit `--check`, CDT-533).**
  Pure-subprocess bash (no LLM, no network). Invocable from any cwd
  inside a git work tree for `--cached` / `--from-commit`.
  `lead-summary.sh [--changelog PATH | --cached | --from-commit REV]
  VERSION` prints the D2-normalized lead of the matching
  `### vX.Y.Z` / `### X.Y.Z` section (strip leading `- ` / `**` /
  trailing ` — …` detail). `VERSION` is `X.Y.Z` or `vX.Y.Z`. Default
  source is `CHANGELOG.md` in cwd. Exit `0` with that one line; `1`
  missing or empty section; `64` usage / not a git repo when a git
  source flag needs one. `--check VERSION SUBJECT` (same source flags)
  exits `0` iff SUBJECT matches `^(feat|fix): v?VERSION — ` and the
  summary after the em-dash equals that lead; else exit `1` with `D2:`
  and the exact expected subject `<feat|fix>: vVERSION — <lead>`
  (prefix from SUBJECT when it is `feat` or `fix`, else `fix`). MUST
  NOT mutate the index or refs. Sibling of `check-ship-history.sh`
  (same `HERE` pattern as `ship-start.sh`).

### Pre-release arc scheme (CDT-633)

Control plane Option C+ (CDT-626): the maintainer ruled the whole Control plane arc ships as a pre-release major. This subsection is the single SoT for arc-versioning policy; `skills/release/SKILL.md` and `AGENTS.md` cite it and MUST NOT fork a second statement of P1.

- **P1 — Arc versioning.** While the Control plane arc is open, every release MUST be `2.0.0-pre.N`: `plugin.json` `"version"` carries `2.0.0-pre.N` (no `v`); the git tag and the CHANGELOG heading carry `v2.0.0-pre.N`. A plain `X.Y.Z` (non-pre) release MUST NOT be cut while the arc is open. The `stable` branch MUST stay at the last 1.x final for the arc; pre-releases ride `master` (the `dev-team-edge` channel). The final cut `v2.0.0` MUST fast-forward `stable`. The arc rule itself is prose-only (AGENTS.md Release Rules note): no gate enforces which arc is open.
- **P2 — Classification decision (B2).** `check-bump-class.sh` MUST keep core-shape classification for pre-release pairs; MUST NOT introduce a new class string. Release→pre-release on the same core stays `invalid`; pre→pre and pre→final on the same core are allowed and classify as the core's line class (`2.0.0` core → `major`); a cross-core move classifies numerically (`1.28.9 → 2.0.0-pre.1` → `major`). The script MUST carry an explanatory comment stating this decision at the same-core branch of `bump_class`.
- **P3 — SECURITY pre-gate.** `security_gate` MUST fail closed on the pre series: a `2.0.0-pre.N` bump classified `major` or `minor` requires the SECURITY.md supported-versions table to track the new core minor (`2.0`). The `-pre.N` suffix MUST NOT weaken the gate: the core-minor derivation strips the suffix, the table row stays `| 2.0.x | Yes |`.
- **P4 — `lead-summary.sh` pre tolerance (R4).** `VERSION` MUST accept `X.Y.Z-pre.N` and `vX.Y.Z-pre.N`. The CHANGELOG heading match and the D2 subject match MUST accept an optional `-pre.N` suffix on the strict `X.Y.Z` forms (extend, not replace). A plain `X.Y.Z` input MUST behave exactly as before.
- **P5 — `push-release.sh` (R3).** The `--tag` validator already matches `v2.0.0-pre.2` (the `[-+]` suffix arm). A test MUST prove the D2 tag-compare path round-trips a pre tag at unit level. (Amended by CDT-633 T9b, commits `47ef47f`/`4be8b52`: the D2 derivation now passes the **full** tag version, so `-pre.N` survives the compare and only `+build` metadata is stripped. The arc fold's CHANGELOG heading and commit subject MUST therefore carry the same `-pre.N` as the tag — canonical form, per P1.)
- **P6 — `check-ship-history.sh` `is_release_tag`.** MUST treat `v2.0.0-pre.N` (optional `v`) as release tags: the one-folded-commit rule (D1) and the D4 halves apply. The comment at the former pre-release exclusion (~L282) MUST be updated. A pre-release tag is the nearest-older tag for `prev_for_tag`, so consecutive arc tags each verify exactly one fold commit.
- **P7 — `gen-supported-versions.sh`.** MUST accept a pre-suffixed version (argument or `plugin.json`), strip the `-pre.N` suffix internally, and emit the table for the core minor. One `--write` therefore covers the whole pre series (the core minor stays `2.0` for the arc). A suffix-free version argument behaves unchanged.
- **P8 — Tolerances: docs-drift and install-test.** `skills/docs-drift/check.py` `security-versions` MUST validate a `plugin.json` at `2.0.0-pre.2` without false drift. `install-test.sh` MUST complete without error against a `plugin.json` at `2.0.0-pre.2`. No version check in either MAY hard-fail on a semver pre-release suffix.
- **P9 — SKILL.md flow.** `/release` SKILL.md MUST document the pre-release flow: explicit `2.0.0-pre.N` version input (bare in `plugin.json`; `v` on tag and CHANGELOG heading), the heading format, the tag/push sequence (unchanged — R3), the classification table (pre→pre allowed; release→pre invalid; pre→final allowed), and the stable-stays rule. It MUST cite "control plane Option C+ (CDT-626)".
- **P10 — Tests.** `test-bump-class.sh` and `test.sh` MUST add: release→pre (invalid), pre→pre (allowed, recorded class), pre→final (allowed), pre with a new Surface (allowed — major). `test-ship-history.sh` MUST add `lead-summary.sh` pre-suffix fixtures and an `is_release_tag` pre-tag D1 fixture. `test-ship-steps.sh` MUST add the `push-release.sh` pre-tag D2 fixture. `test.sh` S11 MUST add a `gen-supported-versions.sh` pre-input case. `skills/docs-drift/test.sh` and `install-test.sh` MUST cover their P8 cases. All fixtures live in temp repos; the live tree is never the test subject.

### Docs drift gate

Goal: a deterministic, LLM-free docs-consistency gate for `/release` — a structural sibling of the SPEC-021 skill-bash lint gate (Step 4.8). **Scope boundary:** SPEC-021 owns the *content* of fenced ```bash blocks (its C1–C4 defect classes); THIS gate owns *structural* documentation drift — index tables, roster tables, page links, and manifest description fields that can silently diverge from the `skills/`, `agents/`, `docs/`, and `.claude-plugin/` surfaces they describe (CDT-708: `commands/` retired). Neither gate inspects what the other owns.

- **D1 — Deterministic checker CLI.** MUST ship `skills/docs-drift/check-docs-drift.sh` as a pure-subprocess CLI (bash and/or python3-stdlib only; no LLM, no network, no third-party dependency), invocable from any cwd. Exit codes: `0` = no unwaived drift, `1` = at least one unwaived finding, `64` = usage error. Each finding prints as one line `<file>: [<check-id>] <message>`; check-ids are `cmd-index`, `agent-roster`, `docs-hub`, `manifest-desc`, `skill-ref`, `skill-name`, `docs-page-links`.
- **D2 — Command-index sync (`cmd-index`).** MUST verify the README `## Commands` index against the real Surface set, bidirectionally (CDT-708: the Surface set is the unflagged `skills/<name>/SKILL.md` files): (a) every user-invocable `skills/<name>/SKILL.md` has an entry in the index (no undocumented Surfaces); (b) every `/name` entry in the index resolves to a user-invocable `skills/<name>/SKILL.md` (no ghost entries, and no row pointing at a skill that sets `user-invocable: false` — indexing an internal engine advertises a non-Surface). Internal, non-user-invoked skills (e.g. `memory-store`) are NOT required to be indexed. A line that starts with `#` inside a fenced block is not a heading and MUST NOT end the `## Commands` section.
- **D3 — Agent-roster sync (`agent-roster`).** MUST verify the agent roster tables against `agents/*.md` — mechanizing the existing critical rule "Do not add agents without updating the README agent roster table" (AGENTS.md "What NOT to Do"), currently enforced only by convention: (a) the AGENTS.md roster table names match `agents/*.md` basenames exactly (count + names, both directions); (b) every README roster-table row names an existing agent file, and every `agents/*.md` basename appears as a literal `` `<name>` `` token within the README Agents section (table row or internal-agents prose line).
- **D4 — Docs-hub page sync (`docs-hub`).** MUST verify `docs/` command pages against documented commands: (a) every `docs/commands/*.md` link in README and `docs/README.md` resolves to an existing file (each documented command's claimed page exists); (b) every `docs/commands/*.md` file is linked from `docs/README.md` (no orphan pages); (c) every user-invocable Surface has a `docs/commands/<name>.md` page (CDT-708: the `docs/commands/` path is kept — the pages document Surfaces, whatever directory the Surface lives in). Commands documented only in index tables, with no page link, are NOT findings for (a)/(b) — a dead or orphaned page is drift.
- **D5 — Manifest description sync (`manifest-desc`).** MUST verify that descriptive fields duplicated between `.claude-plugin/plugin.json` and `.claude-plugin/marketplace.json` `plugins[]` — at minimum `description` — are byte-identical. Version-string sync is explicitly NOT this check: SPEC-002 rules via release Step 4 own it.
- **D6 — Waiver token.** MUST suppress a finding in a markdown source when the offending line, or the line immediately adjacent within the same table/section, carries `<!-- drift-ok: <check-id> -->` naming that check. Waived findings MUST be counted and summarized (`N findings, M waived`) — visible, never silent. JSON manifests cannot carry comments, so `manifest-desc` findings are unwaivable by design (fix, don't waive).
- **D7 — Release gate wiring + mandatory bite-tests.** MUST be wired as `/release` Step **4.9** (after 4.5 include, 4.6 template-var, 4.7 hook-template *reduced/retired per CDT-54*, 4.8 skill-bash): non-zero exit blocks commit and tag until fixed or waived, and the wiring change MUST land with the live tree scanning clean (pre-existing drift fixed or waived in the same change — the gate lands green, never red). Bite-tests are MANDATORY before wiring: for each check-id, back up the target file (`cp` to a scratch path), inject a drift, assert exit `1` naming that check-id, then restore via cp-from-backup — NEVER `git checkout` — and assert the clean tree exits `0`.
- **D8 — MUST NOT (scope boundaries).** The checker MUST NOT inspect fenced ```bash block content (SPEC-021's lint classes), MUST NOT re-check spec structural format (SPEC-008's `check-format.sh` owns that), MUST NOT check version-string sync across the version pair (SPEC-002 / release Step 4 owns that), MUST NOT invoke any LLM or network, and MUST NOT modify any scanned file (report-only; no auto-fix).
- **D9 — Skill-reference liveness (`skill-ref`).** MUST verify every literal `skills/<name>/<file>` path (`.md`/`.sh`/`.py`) mentioned in `skills/**/*.md` (skip any `fixtures/` directory), `agents/*.md`, `AGENTS.md`, and spec `**Covers**` lines plus a `## Covers` section — prose or embedded in a fenced bash block — resolves to a real file on disk (CDT-708: the `commands/*.md` scan root is retired — Surfaces live in `skills/`, so the skills glob already covers them). The same run emits `skill-name` when `skills/<dir>/SKILL.md` frontmatter `name` differs from `<dir>`. Catches a command left delegating to a skill file that was stubbed, renamed, or deleted (the CDT-46-C3 class of defect: a single commit both created a dispatcher delegating to a skill AND stubbed that same skill, and the collision shipped silently because nothing checked it — `/memory validate` was non-functional from v1.1.0 through v1.3.13 as a result). Only checks that the path *exists*; does not evaluate whether the file is a functional skill vs. an intentional deprecation stub (many stubs, e.g. `skills/fix-ticket/SKILL.md`, retain full operational content for delegate use and are legitimate — liveness is the only mechanical signal available without content heuristics).
- **D10 — Docs-page relative-link liveness (`docs-page-links`).** MUST verify every relative markdown link whose path ends in `.md` inside `docs/commands/*.md` resolves to an existing file on disk. Scan set: every `docs/commands/*.md` (flat dir today; any depth if nested later). Extract markdown links `[text](href)`. In scope: relative path ending in `.md` after stripping `#fragment` (and optional `?query` if present — path-only). Examples: `kickoff.md`, `./debug.md`, `../../skills/release/SKILL.md`, `../runbooks/x.md#anchor` → check path `../runbooks/x.md`. Out of scope: `http(s)://`, `mailto:`, bare `#anchor`, non-`.md` paths, absolute `/...`. Resolve: `normpath(join(dirname(source), path))`; emit a finding if the resolved path is not a file. Finding format: `<file>: [docs-page-links] dead relative md link: <href>` (D1 one-line shape; no line number required). Waiver: D6 applies — `<!-- drift-ok: docs-page-links -->` on or adjacent to the offending line. MUST NOT create docs pages for skill-only or legacy stubs; MUST NOT invent `docs/commands/release.md`, `docs/commands/focus.md`, or `docs/commands/blunt.md`. D8 still holds for fenced-bash content inspection as a separate class; relative `.md` links that happen to sit outside fences are structural and in scope. Docs-side sibling of D9 (`skill-ref` on `commands/*.md`); D2–D9 semantics unchanged.

## SHOULD

- SHOULD check spec alignment as part of review (are changed behaviors still spec-compliant?)
- SHOULD report push failures clearly with manual push command if sandbox blocks

## Test

- Verify review delegates to the council engine in diff-mode and collects structured findings. It does not spawn a separate set of 5 sub-agents.
- Verify confidence scoring discards findings below 80
- Verify commit blocked on critical issues
- Verify release updates the version pair identically (`plugin.json` + `CHANGELOG.md`)
- Verify release auto-detects patch vs minor by the AGENTS.md versioning rule (a `feat:` subject alone does not force minor)
- Verify changelog excludes `chore: release` commits
- Verify `/release` aborts (no commit/tag) when `bash skills/agent-memory/sync-includes-check.sh check` exits non-zero (drifted managed-include region), and proceeds when it exits 0
- Verify staged-path hard gate via `bash skills/release/test.sh` (AC-9 cases; exit 0 when green)
- Verify ship-history gate via `bash skills/release/test.sh` (or `test-ship-history.sh`): D1–D4 dirty → exit 1 + `history dirty — rewrite needed`; clean 1:1 and train multi-tag → exit 0
- Verify bump-class gate via `bash skills/release/test-bump-class.sh`: new unflagged `skills/<name>/SKILL.md` + patch → 1; + minor/major → 0; new flagged skill → 0
- Verify the Step 0 epic release=end guard via `bash skills/release/test-step0.sh`: exit `0` ok/skipped; exit `64` usage / detached `HEAD` / guard failure; exit `69` `jq` missing with an epics directory present
- Verify `ship-start.sh` and `push-release.sh` via `bash skills/release/test-ship-steps.sh`: the snapshot's three printed lines and its `--path` and `--clear` modes (`--list`'s table format is exercised indirectly, as check-ship-history.sh's sole tag source); `push-release.sh` pushes only when the tag is at `HEAD`, `--print` prints the command without pushing, and a D2 subject/lead mismatch exits `1` with `D2:` and does not push
- Verify `lead-summary.sh` via `bash skills/release/test-ship-history.sh`: VERSION prints the D2-normalized lead; `--check` pass/fail; `--cached` and `--from-commit` sources; `check-ship-history.sh` invokes the helper
- Verify Step 5 fold-subject wiring via `bash skills/release/test.sh`: `SKILL.md` Step 5 names `lead-summary.sh` and `--check` before `git commit`
- Verify bump-class `--range BASE..TIP` via `bash skills/release/test-bump-class.sh`: reports every violating non-merge commit in the range; `--commit HEAD` alone stays blind to an earlier violation in the same range
- Verify ship-history `--tag-snapshot FILE` via `bash skills/release/test-ship-history.sh`: a release tag retargeted since ship start → `D4:`; a tag since deleted → no finding
- Verify a tagless first release uses the full history, never an empty range (`bash skills/release/test-ship-steps.sh` ship-start tagless case: `LAST_TAG` prints empty)

**Staged-path hard gate:**

1. **Checker CLI (S1–S6):** pair + intended staged → exit `0`; pair + foreign staged → exit `1`, output names staged-path hard gate + every foreign path + no commit/tag/push; unstaged dirty ignored; `--allow-extra` admits extra staged path; missing `--intended` / bad flag → exit `64`.
2. **No index mutation (S5/S9):** script never runs `git reset` / unstage / commit / tag / push.
3. **Step 5 wiring (S7):** after intentional `git add`, before `git commit`; non-zero → no commit/tag/push.

**Ship-history cleanliness gate:**

1. **Checker CLI (H1–H4):** clean 1 tag / 1 fold → exit `0`; D1 multi-commit under one tag → exit `1`, stdout/stderr contains `history dirty — rewrite needed` and a `D1:` line; D2 subject≠lead → `D2:`; D3 fixup → `D3:`; D4 expect-tag mismatch → `D4:`; missing `--since` → `64`.
2. **No ref mutation (H3/H12):** script never runs `git commit` / `tag` / `push` / `rebase` / `reset` / `tag -d`.
3. **Wiring (H5–H9):** `/release` records ship-start and runs checker before success claim; orchestrate Step 11/12 + end-state cite H, no Done/complete on dirty; autopilot never force-pushes on dirty.
4. **Train carve-out:** two sequential tags each with exactly one fold commit → exit `0`.
5. **Fold subject from lead (CDT-533, R4):** `lead-summary.sh VERSION` prints the D2-normalized lead; `--check` mismatch → exit `1` + `D2:` + expected subject; Step 5 SKILL.md derives the subject from `--cached` and `--check`s before `git commit`; `push-release.sh` runs `--check --from-commit` before `git push` (`--print` skips D2).

**Docs drift gate:**

1. **Checker CLI (D1):** run `check-docs-drift.sh` from a non-root cwd on a clean tree → exit `0`; findings (when present) each match `<file>: [<check-id>] <message>`; no network calls, no LLM invocation.
2. **Command index bites both ways (D2):** inject an undocumented Surface (create a stray unflagged skill directory named `zz-test`) → exit `1` with `[cmd-index]`; inject a ghost index row (`/no-such-cmd`) into the README → exit `1` with `[cmd-index]`; a row naming a skill that sets `user-invocable: false` → finding (not indexable).
3. **Roster bites (D3):** remove one row from the AGENTS.md roster table → exit `1` with `[agent-roster]`; add a ghost row naming a nonexistent agent to the README roster → exit `1` with `[agent-roster]`.
4. **Docs hub bites (D4):** point one README command link at a nonexistent `docs/commands/` page → exit `1` with `[docs-hub]`; drop an unlinked orphan page into `docs/commands/` → exit `1` with `[docs-hub]`; a command documented in the index without any page link → no finding.
5. **Manifest description bites (D5):** mutate one character of the `marketplace.json` `plugins[].description` → exit `1` with `[manifest-desc]`; version fields deliberately excluded (mutating only versions produces no finding from THIS gate).
6. **Waiver (D6):** add `<!-- drift-ok: cmd-index -->` beside an injected ghost entry → exit `0`, summary reports `1 waived`; a `drift-ok: docs-hub` waiver on the same line does NOT suppress a `cmd-index` finding.
7. **Gate wiring + restore discipline (D7):** `/release` dry run with an injected roster drift → release blocked at Step 4.9 before commit/tag; every bite-test injection above restored via cp-from-backup (assert `git status` clean afterwards; `git checkout` never invoked by the fixture harness).
8. **Scope boundaries (D8):** a fenced-bash defect (SPEC-021 class) and a spec missing its `## Validation` section (SPEC-008 class) both produce NO finding from this checker; scanned files are byte-identical before/after a run.
9. **Skill-reference liveness (D9):** inject a dangling reference (edit a `skills/<name>/SKILL.md` file to mention a `skills/no-such-skill/SKILL.md` path) → exit `1` with `[skill-ref]`; a reference to an existing skill file → no finding; a reference embedded inside a fenced bash block (e.g. `skills/plugin-dir.sh file skills/x/y.sh`) is checked identically to plain prose. The same check fires for a dangling path in `skills/**/*.md` and on a spec `**Covers**` line, and does not fire for `skills/**/fixtures/`. A `SKILL.md` whose frontmatter `name` differs from its directory → exit `1` with `[skill-name]`. A `# comment` inside a fence does not end `## Commands`.
10. **Docs-page-links (D10):** inject dead relative `./zz-nope.md` into a `docs/commands/*.md` → exit `1` with `[docs-page-links]`; inject/keep a live relative link (e.g. `./status.md` where file exists) → no finding for that href; clean tree exit `0`.

## Validation

- Review of clean code produces no critical findings
- Review of code with obvious bug produces critical finding with file:line
- Release with no commits since tag reports "Nothing to release"
- After release: plugin.json and CHANGELOG.md versions match
- Docs drift gate: `bash skills/docs-drift/test.sh` exits 0; live tree `check-docs-drift.sh` exits 0; Step 4.9 present in `skills/release/SKILL.md`
- Staged-path hard gate: `bash skills/release/test.sh` exits 0; foreign staged → exit 1, lists every foreign path, no commit/tag/push
- Step 5 wiring: `check-staged-paths.sh` after intentional `git add`, before `git commit` in `skills/release/SKILL.md`
- Ship-history gate: `check-ship-history.sh` D1–D4 fixtures green; `/release` + end-state + orchestrate Step 11/12 cite H without forking predicate; autopilot dirty → exact halt phrase, no Done
- All-suites gate: Step 4.13 present in `skills/release/SKILL.md`; `bash tools/run-all-tests.sh --jobs 8` exits 0 on the release checkout
- Fold-commit subject (CDT-533): `lead-summary.sh` fixtures green; Step 5 names the helper and `--check` before `git commit`; `push-release.sh` D2 mismatch does not push

## Open Questions

- [ ] Should review-and-commit auto-fix nitpicks instead of just reporting them?
- [ ] Is the 80 confidence threshold optimal, or should it be configurable per project?

(Resolved 2026-11-12, CDT-633: release supports pre-release versions — see "Pre-release arc scheme".)

## Acceptance criteria

Format and rules: SPEC-033 M14(g) and M14(h). Each ticket that ships through M14 has one `### <ticket_id>` subsection below.

### CDT-533

- **A.** `skills/release/lead-summary.sh VERSION` prints the D2-normalized lead of `### vVERSION` or `### VERSION` in `CHANGELOG.md` (strip leading `- `, `**`, and trailing ` — …` detail) and exits 0 with that one line. Missing or empty section exits 1. Bad argv exits 64. `--cached` reads `git show :CHANGELOG.md`. `--from-commit REV` reads `git show REV:CHANGELOG.md`. `--changelog PATH` overrides the path.
  Verify: bash skills/release/test-ship-history.sh
- **B.** `lead-summary.sh --check VERSION SUBJECT` (same source flags as A) exits 0 iff SUBJECT matches `^(feat|fix): v?VERSION — ` and the summary after the em-dash equals the A lead. Mismatch or empty lead exits 1; output contains `D2:` and the exact expected subject `<feat|fix>: vVERSION — <lead>` (prefix from SUBJECT when it is `feat` or `fix`, else `fix`). The helper does not mutate the index or refs.
  Verify: bash skills/release/test-ship-history.sh
- **C.** `/release` Step 5, after the staged-path gate and before `git commit`, sets the fold subject to `<feat|fix>: vX.Y.Z — $(lead-summary.sh --cached X.Y.Z)` (the operator picks only `feat:` / `fix:` and the version), then runs `--check --cached` on that subject. Non-zero → do not commit, tag, or push. `SKILL.md` Step 5 names `lead-summary.sh` and `--check` before `git commit` and does not instruct a hand-written summary.
  Verify: bash skills/release/test.sh
- **D.** `push-release.sh` runs B (`--from-commit` of the tag SHA) after the tag-at-HEAD precondition and before `git push`. Mismatch exits 1, does not push, leaves the remote unchanged, and output contains `D2:` plus the expected subject. `--print` skips D2. A matching lead still pushes.
  Verify: bash skills/release/test-ship-steps.sh
- **E.** `check-ship-history.sh` D2 lead extraction invokes `lead-summary.sh` (sibling path, same `HERE` pattern as `ship-start.sh`). It has no `normalize_lead` or `changelog_lead_for` function of its own. Existing D2 mismatch fixtures still exit 1 with a `D2:` line.
  Verify: bash skills/release/test-ship-history.sh

### CDT-633

- **AC1.** `check-bump-class.sh` classifies, in test mode: `1.28.9 → 2.0.0-pre.1` → major; `2.0.0-pre.1 → 2.0.0-pre.2` → major (same-core pre→pre); `2.0.0-pre.9 → 2.0.0` → allowed. Still rejects `2.0.0 → 2.0.0-pre.1` (release→pre on same core) and any version-down move.
  Verify: bash skills/release/test-bump-class.sh
- **AC2.** Pre→pre classification decision recorded per ruling: core-shape classification kept, with an explanatory comment in `check-bump-class.sh` and test coverage. No new class string. The SECURITY.md pre-gate (`security_gate`) keeps failing closed on the pre series: a `2.0.0-pre.N` major-class bump requires the SECURITY table to track minor `2.0`.
  Verify: bash skills/release/test-bump-class.sh
- **AC3.** `lead-summary.sh` accepts `2.0.0-pre.2` (or `v2.0.0-pre.2`) for: VERSION input, CHANGELOG heading `### v2.0.0-pre.N`, and D2 commit-subject `v2.0.0-pre.N`. Existing strict `X.Y.Z` regexes (L109/153/235) extended, not replaced.
  Verify: bash skills/release/test-ship-history.sh
- **AC4.** `push-release.sh` accepts `--tag v2.0.0-pre.2` and its D2 tag-compare path works at unit level (no real push).
  Verify: bash skills/release/test-ship-steps.sh
- **AC5.** `check-ship-history.sh` `is_release_tag` includes `v2.0.0-pre.N` tags: they satisfy the one-folded-commit rule and D1 checks. Comment at ~L282 ("pre-release excluded") updated to match.
  Verify: bash skills/release/test-ship-history.sh
- **AC6.** `gen-supported-versions.sh` accepts a pre version input (e.g. `2.0.0-pre.2`), strips the `-pre.N` suffix internally, and emits a table tracking minor `2.0`. One `--write` covers the whole pre series.
  Verify: bash skills/release/test.sh
- **AC7.** docs-drift `security-versions` check (`skills/docs-drift/check.py`) validates a plugin.json at `2.0.0-pre.2` without false drift.
  Verify: bash skills/docs-drift/test.sh
- **AC8.** `install-test.sh` completes without error against a plugin.json at `2.0.0-pre.2`.
  Verify: bash install-test.sh
- **AC9.** `skills/release/SKILL.md` documents the pre-release flow: explicit `2.0.0-pre.N` version input (plugin.json bare, no `v`; tag and CHANGELOG heading `v2.0.0-pre.N`), CHANGELOG heading format, tag/push sequence, pre→pre allowed / release→pre invalid / pre→final allowed, and the stable-stays rule (`stable` untouched during the arc; fast-forwarded only at the final `v2.0.0` cut). Cites "control plane Option C+ (CDT-626)".
  Verify: bash skills/release/test.sh
- **AC10.** AGENTS.md Release Rules carry the arc-versioning note: all arc releases are `2.0.0-pre.N`; final cut is `v2.0.0` fast-forwarding `stable`; no plain `X.Y.Z` release while the arc is open. Arc rule is prose-only — no gate enforces it.
  Verify: bash skills/release/test.sh
- **AC11.** `skills/release/test-bump-class.sh` (and `skills/release/test.sh` suite) extended with: release→pre (invalid), pre→pre (allowed, recorded class), pre→final (allowed), pre with new Surface (allowed — major).
  Verify: bash skills/release/test-bump-class.sh
- **AC12.** [process] Full release test suite (`skills/release/test.sh`) and docs-drift test suite pass in CI on the PR.
- **AC13.** [process] Review confirms the maintainer can run `/release` for a pre-release by following SKILL.md alone, without improvisation.

### CDT-608

- **AC1.** `skills/release/SKILL.md` Step 3 carries the manual-copy fallback block for classifier refusals: it names both version-pair files (`CHANGELOG.md`, `.claude-plugin/plugin.json`), writes the refused content to a scratch file under `"${TMPDIR:-/tmp}/"` (never a bare `/tmp/…` writable path) and moves it into place with `cp`/`mv`, retries the refused `Edit`/`Write` at most once before falling back, and never instructs a runtime write to `.claude/settings.local.json`. The block states the scoped-allow seeding comes from `/setup orchestration` (SPEC-005) and that a probe refusal there uses this same fallback.
  Verify: bash skills/release/test.sh
- **AC2.** [process] `bash tools/run-all-tests.sh` exits 0 and every `/release` gate passes with the fallback text in place.

### CDT-655

- **A.** New `skills/release/refuse-pre-keyword.sh` refuses (exit 1) a bump keyword (`patch`, `minor`, `major`) when the current `plugin.json` version carries a pre-release suffix — stderr names CDT-655 and requires an explicit version. A final version passes (exit 0) for every keyword; a `v`-prefixed pre version refuses; usage errors (no args, two args, unknown keyword, non-repo cwd, unreadable plugin.json) exit 64. The script is a subprocess CLI (never sourced) and mutates nothing.
  Verify: bash skills/release/test-refuse-pre-keyword.sh
- **B.** `/release` Step 1 rule 2 runs the guard before computing from a keyword and halts the release on rc 1 — no version computed, no pair bump, no commit, tag, or push — and names `/release <explicit-version>` as the only way forward while the version carries a pre-release suffix (SPEC-010 § Pre-release arc scheme P1; the CDT-628 mid-arc cut is the recorded failure).
  Verify: bash skills/release/test-refuse-pre-keyword.sh
- **C.** The autopilot land step (`skills/autopilot/end-state.md` §5-release) runs the same guard BEFORE invoking `/release <AUTOPILOT_BUMP>` and halts the ship-choice on refusal (`ship-choice halt: bump keyword refused on a pre-release version — explicit version required (CDT-655)`), with no land, no land-no-release commit/push. Land-no-release (`bump=master`) is out of scope — the sentinel never computes a version.
  Verify: bash skills/autopilot/test-end-state-safety.sh
- **D.** The pre→final arc cut (`2.0.0-pre.9 → 2.0.0`) stays reachable through an EXPLICIT version argument only — Step 1 rule 1 is untouched, and `check-bump-class.sh`'s class table (including the allowed pre→final row) is unchanged: this guard judges HOW the version was chosen (keyword vs explicit), never the pair itself.
  Verify: bash skills/release/test-bump-class.sh

### CDT-612

- **A.** The Setup & Configuration guide records the `--plugin-dir` vs installed-plugin semantics once, as a section under the Upgrading neighborhood: the installed plugin works alone; `--plugin-dir` pins the checkout version for one session; a `--plugin-dir` plugin whose manifest name matches an installed plugin replaces it silently for that session; no uninstall or disable is needed; only the loaded copy's hooks, commands, and agents run; `claude plugin list` still shows the marketplace row as enabled (it reflects settings, not the session); the `--debug` log line in `~/.claude/debug/` (`Plugin "<name>" from --plugin-dir overrides installed version`) records the swap; and the `"<manifest-name>@inline": false` settings escape hatch loads the installed copy instead. Every claim matches the cited upstream page (code.claude.com/docs/en/plugins/loading.md § "Name conflicts"), the section links it, and no claim exceeds the source.
  Verify: bash skills/docs-drift/test.sh
- **B.** Precedence compares the manifest name in `.claude-plugin/plugin.json` (`dev-team`), not the marketplace entry name — the section states this and names both marketplace entries (`dev-team`, `dev-team-edge`) as carrying the same manifest name, so a reader cannot "fix" the name.
  Verify: bash skills/docs-drift/test.sh
- **C.** The docs hub's Setup & Configuration row carries a `--plugin-dir` semantics keyword so the section is discoverable from the guides index; no new row and no new file; no committed doc presents `--plugin-dir` as a required launch step; the docs-drift findings stay at the waived baseline.
  Verify: bash skills/docs-drift/test.sh
- **D.** [process] The section follows the house style (active voice, imperative, one instruction per sentence, sentences under 20 words, sentence-case headings, code font for commands and paths), and the change lands as a patch fold whose release gates run green (`bash tools/run-all-tests.sh` exits 0; the docs-drift suite and checker stay at the waived baseline): the CHANGELOG entry plus the `plugin.json` Z-bump ride the same commit, with no `commands/*.md` added and no behavior change.

### CDT-615

- **A.** Gate 4.5 runs the managed-include drift-gate as bash: `skills/release/SKILL.md` Step 4.5 resolves `skills/agent-memory/sync-includes-check.sh` through `plugin-dir.sh file` and runs `bash "$X" check`; the drift-fix instruction runs `bash "$X" apply`. The step contains no `python3` and no interpreter other than bash, so the gate runs unattended on a host that forbids ad-hoc interpreters.
  Verify: bash skills/agent-memory/test-sync-includes-check.sh
- **B.** `sync-includes-check.sh` carries the retired python engine's contract: exit 0 clean / 1 drift or marker-partial error / 64 usage; the region grammar (open marker ends its line, close marker exact modulo whitespace), the body byte-compare, the partial expansion (comment block stripped through the first lone `-->`, blank edges trimmed, `<AGENT>` substituted), the path-safety rejections (`~`, absolute, `..`, symlink escape, missing partial), and the drift block (`DRIFT: <file> (agent=<X>, partial=<partial>)` + a unified diff labelled `in-file` / `partial-expanded` with no temp path leaked) + the `<N> managed include region(s) drifted from their partial.` summary.
  Verify: bash skills/agent-memory/test-sync-includes-check.sh
- **C.** `apply` rewrites each file bottom-up, reports `apply: rewrote N region(s).`, and aborts before any write on a marker/partial error, including an error in a region later in the same file. It writes only the scanned file and preserves that file's final-newline state (a file ending without a newline stays that way). The golden suite runs every apply against a scratch `--root`, never `$ROOT`.
  Verify: bash skills/agent-memory/test-sync-includes-check.sh
- **D.** Retirement is single-implementation: the python engine and its suite are deleted in the same change set that proves the port green, and no product file references them (`grep -rn 'sync-includes\.py' --exclude-dir=.git --exclude-dir=.worktrees .` returns nothing outside `CHANGELOG.md` history).
  Verify: bash skills/agent-memory/test-sync-includes-check.sh
- **E.** macOS portability: the script uses no `md5sum`, POSIX awk only, `mktemp` under `${TMPDIR:-/tmp}`, and no bash-4-only construct; `bash -n` passes on both the script and its suite.
  Verify: bash skills/agent-memory/test-sync-includes-check.sh
- **F.** [process] The port lands as a patch fold (internal mechanism, unchanged gate surface): the CHANGELOG entry and the `plugin.json` Z-bump ride the same commit, `bash tools/run-all-tests.sh` exits 0, and the next `/release` fold runs Step 4.5 exactly as written (no hand-run substitute) with the gate exiting 0.

### CDT-692

- **A.** New `skills/release/check-control-plane-version.sh` — a pure-subprocess bash CLI (never sourced; no LLM, no network; mutates no index and no refs). Invocation: `check-control-plane-version.sh [--against REF]`; REF defaults to `HEAD`, and an unresolvable explicit REF exits 64. The change set is every tracked-or-staged repo path whose content differs between REF and the current worktree/index state — the same window `/release` Step 1/2 gathers (commits since the previous release tag plus the uncommitted fold content). Exit codes: `0` pass, `1` violation, `64` usage.
  Verify: bash skills/release/test-control-plane-version.sh
- **B.** Violation (exit 1): one or more change-set paths under `control-plane/` other than `control-plane/VERSION` itself, while the worktree `control-plane/VERSION` equals the value at REF or is not strictly greater. The failure message names the gate, both version values (`REF` → worktree), and states that commit/tag/push MUST NOT proceed until `control-plane/VERSION` is bumped. Fail-closed (exit 1) when `control-plane/VERSION` is missing or unparseable on either side while `control-plane/` code changed; a VERSION-only change set fails closed on the worktree value only.
  Verify: bash skills/release/test-control-plane-version.sh
- **C.** Pass (exit 0): no change-set path under `control-plane/` (a plugin-only release); a change set whose only `control-plane/` path is `control-plane/VERSION` (a service-only release); and a `control-plane/` code change whose worktree `VERSION` is strictly greater than REF's. Equal or lower never passes when code changed.
  Verify: bash skills/release/test-control-plane-version.sh
- **D.** `/release` wiring: `SKILL.md` gains Step 4.14 (after Step 4.13, still pre-commit): resolve the checker through `plugin-dir.sh file` and run it with `--against "$LAST_TAG"` (the Step 0.5 `LAST_TAG`). When `LAST_TAG` is empty (tagless first release) the step skips with one line. Non-zero → **Do NOT commit, tag, or push** (same halt semantics as Steps 4.5–4.13). The release train (SPEC-023 M7/M10) inherits the gate by driving `/release` and carries no copy of the logic.
  Verify: bash skills/release/test-control-plane-version.sh
- **E.** Test suite `skills/release/test-control-plane-version.sh`: hermetic temp git repos only (never the live worktree or live index), covering at minimum — code changed without a VERSION bump → exit 1 naming the bump; code changed with a strictly greater VERSION → exit 0; no `control-plane/` change → exit 0; a VERSION-only change → exit 0; missing or unparseable VERSION with a code change → exit 1; usage errors → exit 64.
  Verify: bash skills/release/test-control-plane-version.sh
- **F.** [process] The suite is discovered by `tools/run-all-tests.sh` and passes (the Step 4.13 all-suites gate runs it on the next `/release`).

### CDT-825

  The CDT-812 shipped close leg fires only on a master commit whose subject names
  the ticket (SPEC-044 ### CDT-812 AC1b, word-boundary match). Release `v2.9.34`
  (`f6353ca8`) named CDT-823 only in CHANGELOG detail after an inner ` — ` inside
  the bold lead, so the D2-normalized fold subject omitted the id and chiefd
  0.9.25 served CDT-823 with `shipped: null` while CDT-812, CDT-819, and CDT-822
  read `shipped: true`. The release gate must refuse a fold subject that omits a
  ticket the release ships.

- **AC1.** `lead-summary.sh --check` gains the fold-ticket arm: when the matching `### vX.Y.Z` section's lead bullet names shipped tickets — a trailing `(slug, …)` list at the end of the raw bold span, the same list the fold sweep closes on (`skills/backlog/fold-sweep.sh` reads the lead's trailing parens) — a SUBJECT whose summary does not end with that same `(slug, …)` list exits 1, and the output names every missing slug. A section whose lead bullet carries no trailing slug list behaves exactly as before: no new requirement, no new failure. The arm reads the section from the same source `--check` already reads (`--changelog` / `--cached` / `--from-commit`). `check-ship-history.sh` D2 never calls `--check` (it extracts the lead and compares), so historical tags never retro-fail this arm.
  Verify: bash skills/release/test-ship-history.sh
- **AC2.** The refusal is pinned in a temp repo (never the live tree): a release for ticket CDT-X whose CHANGELOG section lead ends `(CDT-X)` but whose fold subject omits `(CDT-X)` fails `--check` with the missing id named; the same release with the subject ending `(CDT-X)` passes. A multi-ticket fold `(CDT-X, CDT-Y)` passes only when the subject ends with the full list — a subject that names one of the two slugs fails and names the other.
  Verify: bash skills/release/test-ship-history.sh
- **AC3.** Both commit-subject seams enforce the arm through the one `--check` call — no second gate copy: `/release` Step 5's pre-commit `--check --cached` refuses the commit (no commit, tag, or push), and `push-release.sh`'s pre-push `--check --from-commit` refuses the push (remote unchanged, exit 1). The autopilot merge path (`skills/autopilot/end-state.md` §5-release) inherits through `/release`; `end-state.md` gains no copy of the rule.
  Verify: bash skills/release/test-ship-steps.sh
- **AC4.** The commit-style section of `skills/release/SKILL.md` (Step 5) states the rule: a release that ships a ticket ends its CHANGELOG lead bullet and its fold subject with the ticket list `(slug, …)`, because the shipped close leg reads that subject — a subject that omits the id leaves the run never reading Shipped. The same section states the authoring constraint the arm implies: the lead bullet must end with the list so D2 normalization keeps it — an inner ` — ` between the summary and the list cuts the list out of the normalized lead, and the gate refuses until the lead names the list after its last ` — `.
  Verify: bash skills/release/test.sh
- **AC5.** [process] CDT-825 ships as a patch release through `/release` with the version triple at one version (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json` — the root `package.json` rides until CDT-827 ships), and the CDT-825 fold subject ends `(CDT-825)` and passes the new gate: the gate is dogfooded on its own release fold.

### CDT-827

  Release `v2.9.36` (`e2e2242e`) bumped `CHANGELOG.md` and `.claude-plugin/plugin.json`
  but not the root `package.json` — the DSH bundle manifest — and CI failed on one
  assertion in `dsh/dsh-test.sh`: `bundle version matches .claude-plugin/plugin.json`.
  The `/release` skill names the version as the required pair (`CHANGELOG.md`,
  `plugin.json`), Step 3 bumps only those two, Step 4 verifies only those two, and no
  release gate mirrors the CI assertion, so the mismatch reached the tag and the push.
  The release also did not run the suites after the bump. `/release` must bump every
  version surface CI checks — from one list — and stop at a mismatch before the tag.

- **AC1.** New `skills/release/check-version-surfaces.sh` — a pure-subprocess bash CLI (never sourced; no LLM, no network; mutates no index and no refs; **no `node` dependency** — `dsh/dsh-test.sh`'s `require_cmd node` and exit-77 skip protocol must not gate a release step). It reads the three version surfaces from the worktree: the newest `### vX.Y.Z` heading in `CHANGELOG.md`, the `.claude-plugin/plugin.json` `"version"` field, and the root `package.json` `"version"` field. Exit codes: `0` all three equal (the changelog heading's leading `v` is the only allowed difference), `1` on a mismatch or a missing/unparseable version on any surface (fail-closed), `64` usage. The failure message names the gate and all three values. The assertion mirrors `dsh/dsh-test.sh`'s bundle-version check plus the Step 4 pair check; `dsh/dsh-test.sh` itself is unchanged and stays the CI backstop.
  Verify: bash skills/release/test-version-surfaces.sh
- **AC2.** Pass and fail pinned in hermetic temp fixtures (never the live tree): all three surfaces equal → exit 0; `plugin.json` bumped but `package.json` stale → exit 1 naming `package.json` (the v2.9.36 shape); `package.json` ahead of the pair → exit 1; a missing or unparseable changelog heading or JSON version → exit 1; a `v`-prefix-only difference between the changelog heading and the JSON fields → exit 0.
  Verify: bash skills/release/test-version-surfaces.sh
- **AC3.** `/release` bumps all three surfaces from one list: Step 3 gains the root `package.json` bump beside the pair (one declared version drives all three), Step 4 verifies all three, and Step 5 stages `package.json` as a version surface — `check-staged-paths.sh` S2's always-allowed version set gains `package.json`.
  Verify: bash skills/release/test-version-surfaces.sh && bash skills/release/test.sh
- **AC4.** New pre-commit gate: `/release` gains Step 4.15 (after Step 4.14) — resolve the checker through `plugin-dir.sh file` and run it before the fold commit. Non-zero → **Do NOT commit, tag, or push** (the same halt semantics as Steps 4.5–4.14). The release train (SPEC-023) inherits the gate by driving `/release` and carries no copy of the logic.
  Verify: bash skills/release/test-ship-steps.sh
- **AC5.** The fixture-release proof: a fixture release whose fold bumps only two surfaces (`CHANGELOG.md` + `plugin.json`, `package.json` left stale) fails the pre-tag check with exit 1 naming `package.json`, and the same fixture with all three bumped passes — the Step 4.15 gate refuses the two-surface fold before the commit.
  Verify: bash skills/release/test-ship-steps.sh
- **AC6.** Every doc that names the version set names all three surfaces: `skills/release/SKILL.md` drops the "version pair" wording in Step 3/Step 4 (headings and prose), `AGENTS.md` "Two files must have matching versions" names the three files, and SPEC-002's version-pair MUST is amended to the three-surface contract — `marketplace.json` still MUST NOT carry a version. This resolves CDT-825 AC5's "the root `package.json` rides until CDT-827 ships" note.
  Verify: bash skills/release/test.sh
- **AC7.** The plugin self-edit allow set (SPEC-005 / CDT-608; `skills/init-orchestration/SKILL.md`) gains `Edit(/package.json)` — seeded under the same plugin-marker condition as the pair — so the Step 3 `package.json` edit is classifier-safe; the Step 3e manual-copy fallback stays the refusal safety net.
  Verify: bash skills/init-orchestration/test-orch-allowlist.sh
- **AC8.** [process] CDT-827 ships as a patch release through `/release` with all three version surfaces at one version, the fold subject ending `(CDT-827)`, and Step 4.13 (all suites) green — the dogfood fold proves the new gate on its own release.

## Version History

| Date | Change |
|------|--------|
| 2026-12-14 | CDT-827 scoped (light): release `v2.9.36` (`e2e2242e`) bumped only the version pair, so the root `package.json` (the DSH bundle manifest) lagged and CI failed on `dsh/dsh-test.sh`'s `bundle version matches .claude-plugin/plugin.json` — the mismatch reached the tag and the push because `/release` names two version surfaces while CI checks three, and no release gate mirrors the CI assertion. New `### CDT-827` ACs: a node-free `skills/release/check-version-surfaces.sh` checks all three surfaces fail-closed (ACs 1–2; chosen over re-running `dsh/dsh-test.sh`, whose `node` requirement and exit-77 skip protocol would gate a release step fail-open), Step 3 bumps all three from one list and Step 4 verifies them (AC3), a new Step 4.15 pre-commit gate halts the release on mismatch before commit/tag/push (AC4), a fixture two-surface fold fails the gate (AC5), every doc that names the version set — SKILL.md, AGENTS.md, SPEC-002's pair MUST — names all three (AC6), the CDT-608 self-edit set gains `Edit(/package.json)` (AC7), and AC8 is the `[process]` release AC (patch; subject ends `(CDT-827)`). Scope bound: `dsh/dsh-test.sh` is unchanged and stays the CI backstop; `marketplace.json` stays version-less; `control-plane/VERSION` keeps its own CDT-692 gate. |
| 2026-12-13 | CDT-825: fold subject names the shipped tickets — `lead-summary.sh --check` refuses (exit 1, ids named) a fold subject whose summary does not end with the `(slug, …)` list the `### vX.Y.Z` CHANGELOG lead names, so the CDT-812 shipped close leg (SPEC-044 ### CDT-812 AC1b) can never be starved by a release commit that omits the id (the v2.9.34 defect: `f6353ca8` served CDT-823 `shipped: null`). Both `--check` seams enforce — Step 5 pre-commit and `push-release.sh` pre-push; `check-ship-history.sh` D2 is unchanged (no historical retro-fail). Scope bound: the gate keys on the CHANGELOG lead's own slug list, so a section that names no ticket anywhere fails open — the CHANGELOG stays the ship-scope SoT. The slug-list grammar is re-derived in `lead-summary.sh` beside `fold-sweep.sh`'s existing parser (fold-sweep untouched; `EXTRACT-DEFERRED: pre-existing-dup`). `### CDT-825` ACs 1–5; AC5 is the `[process]` release AC. |
| 2026-12-01 | CDT-692: control-plane version gate — new `skills/release/check-control-plane-version.sh` fails a `/release` that changes `control-plane/` without a strictly greater `control-plane/VERSION` (fail-closed on missing/unparseable VERSION); `SKILL.md` Step 4.14 runs it against `LAST_TAG` before the fold commit; the release train inherits by invocation, no copy. `### CDT-692` ACs A–F. |
| 2026-11-30 | CDT-708 T13 (spec amendments): the Bump-class gate's Surface predicate (B1–B6) retargets from added `commands/*.md` files to added user-invocable `skills/<name>/SKILL.md` files (design call (b): a new unflagged skill is the new-Surface shape; a flagged skill and any sub-doc are not), delegating to the shared `skills/release/detect-surfaces.sh` helper (SPEC-041 AC8). Docs-drift D2 keys the `cmd-index` index on the unflagged-skill Surface set, D4 gains the per-Surface docs page, D9's scan set drops the `commands/*.md` root; the Test bites (D2, D9, bump-class) re-key their injections. |
| 2026-11-24 | CDT-615: gate 4.5 moves to bash — `skills/agent-memory/sync-includes-check.sh` is the single implementation of the managed-include drift-gate (check + apply), the Step 4.5 fence resolves and runs it through `plugin-dir.sh file`, and the retired python engine plus its suite are deleted in the same change set. Contract, exit table, and drift-diff shapes are pinned by `skills/agent-memory/test-sync-includes-check.sh`. Patch class: the gate surface is unchanged. `### CDT-615` ACs A–F. |
| 2026-11-23 | CDT-612: `--plugin-dir` vs installed-plugin semantics documented once — `docs/setup.md` gains "Running from a checkout: `--plugin-dir` semantics" (all eight points, cited to code.claude.com loading.md § "Name conflicts": silent same-manifest-name replacement for one session, `plugin list` still enabled, the `--debug` override log line, the `@inline: false` escape hatch; precedence compares the manifest name `dev-team`, not the marketplace entry name), and the docs hub's Setup row gains the keyword. Docs-only; no behavior change. `### CDT-612` ACs A–D. |
| 2026-11-21 | CDT-655: keyword-on-pre refusal — new `skills/release/refuse-pre-keyword.sh` refuses `patch`/`minor`/`major` while `plugin.json` carries a pre-release suffix (a keyword there computes the final `X.Y.Z` and cuts the arc mid-flight — the CDT-628 failure); `/release` Step 1 rule 2 and the autopilot land step (`end-state.md` §5-release) both run the guard and halt for an explicit version. The pair-class table is unchanged; the pre→final arc cut stays reachable through an explicit version only. `### CDT-655` ACs A–D. |
| 2026-11-19 | CDT-608: `/release` Step 3 gains the documented manual-copy fallback for host-classifier refusals of version-pair edits — one retry, then scratch file under `"${TMPDIR:-/tmp}/"` + `cp`/`mv`; never a runtime `.claude/settings.local.json` write. Pairs with the `/setup orchestration` scoped-allow seeding and live self-edit probe (SPEC-005 `### CDT-608`). `### CDT-608` ACs. |
| 2026-11-16 | CDT-628-C1 service-directory carve-out: S7 gains the service-only-release rule — the staged `control-plane/` paths ride `--intended` exactly like product paths; the S2/S4 exact-strings predicate is unchanged, so an undeclared service path still fails and no directory/glob membership is added. Test cases land in `skills/release/test.sh` (service path passes when declared, fails when not). |
| 2026-11-12 | CDT-633: pre-release arc scheme (control plane Option C+ / CDT-626) — new P1–P10; `is_release_tag` admits `v2.0.0-pre.N`; `lead-summary.sh` accepts pre suffixes; `gen-supported-versions.sh` strips `-pre.N`; core-shape classification kept (no new class string); SECURITY gate fails closed on the pre series. Open question on pre-release support resolved. `### CDT-633` ACs 1–13. |
| 2026-10-10 | CDT-534: Step 4.13 pointer runs `bash tools/run-all-tests.sh --jobs 8`; contract SPEC-030 R1–R17, R36–R38. |
| 2026-10-08 | CDT-533: fold-commit subject from CHANGELOG lead. New R4 `lead-summary.sh`; H6.2 pre-commit `--check --cached`; R3 pre-push D2 (`--print` skips); D2 lead extraction is that CLI (no second normalizer in `check-ship-history.sh`). `### CDT-533` ACs A–E. |
| 2026-10-02 | CDT-371 / CDT-391: the release bump is the version pair. Steps 4.6 and 4.12 are named. CDT-54 Task 2 is landed. Review does not spawn 5 sub-agents. Covers includes `skills/docs-drift/`. |
| 2026-10-01 | WP 3-05 (W2-43): `/review-and-commit` is `/council --diff --tier full` plus optional pre-steps and the commit gate. The user-facing headings live only in `skills/council/templates/legacy-review.md`. |
| 2026-10-01 | WP 2-03 (CDT-273, W1-60): D9 scans `skills/**/*.md` (not `fixtures/`), `agents/*.md`, `AGENTS.md`, and spec `**Covers**` lines. New check-id `skill-name`. A `#` line inside a fence does not end a heading section. D1–D10 stay the check range. |
| 2026-09-26 | WP 1-03 (CDT-425, CDT-341, CDT-274, W1-03, W1-05, W2-39, W3-41): B1 `--cached` reads `plugin.json` from the index; new `--range` mode. B2 counts top-level `commands/<name>.md` only, counts a rename as added (`--no-renames`), and accepts a semver pre-release suffix. B4 CI checks every non-merge commit of the event range; the Step 0.6 installer warns when it overrides existing hooks. D4 reads a Step 0.5 tag snapshot (`--tag-snapshot`, H2) instead of tag reflogs, and reads tags by full refname. S2 strips a leading `./`; S3 reads with `-z`. Release: a tagless first release uses the full history; auto-detect follows AGENTS.md (a `feat:` subject alone does not force minor). |
| 2026-09-25 | WP 1-01 (CDT-269): Step 4.13 all-suites gate pointer — `bash tools/run-all-tests.sh` blocks commit and tag on non-zero; contract in SPEC-030 R1–R17. |
| 2026-08-16 | Bump-class gate (B1–B6): new `commands/*.md` requires minor/major; `check-bump-class.sh` + `githooks/pre-commit` on master + `/release` Step 4.11 + CI. |
| 2026-08-09 | CDT-188: ship-history cleanliness gate (H1–H12) — dirty D1–D4 (multi-commit-per-tag, subject/CHANGELOG mismatch, repair-class, tag retarget); window W per ship; `check-ship-history.sh`; interactive confirm rewrite vs autopilot halt `history dirty — rewrite needed`; cite-not-fork from release/orchestrate/end-state; no Done/complete on dirty. |
| 2026-08-09 | CDT-189: staged-path hard gate (S1–S9) — `check-staged-paths.sh` index-only allowlist (version pair ∪ intended ∪ `--allow-extra`); exit 0/1/64; fail-closed no auto-reset; Step 5 post-add pre-commit; Covers + `skills/release/test.sh`. |
| 2026-08-07 | CDT-180: D10 `docs-page-links` — relative `*.md` hrefs in `docs/commands/*.md` must resolve (path only; fragment stripped). D1 check-id list extended; D2–D9 unchanged. Docs-side sibling of D9. |
| 2026-08-06 | CDT-131: Release MUST is a version **pair** (CHANGELOG + plugin.json); marketplace.json no longer carries/requires `plugins[].version`. |
| 2026-08-03 | D9 added: `skill-ref` check — every `skills/<name>/<file>` path referenced from `commands/*.md` must exist. Direct response to discovering `/memory validate` was non-functional since v1.1.0 (CDT-46-C3 stubbed `skills/validate-memory` in the same commit that created a dispatcher delegating to it). Landed alongside restoring `skills/validate-memory` and `skills/memory-compress` (same defect class, same commit) and fixing two independent dangling refs (`commands/spec.md` dead Task-6 fallback prose ×3, `commands/retro.md` `GATE_SH` mis-resolved to a nonexistent `freshness-gate.sh` instead of `skills/retro-gate/gate.sh`). |
| 2026-07-22 | CDT-52 / CDT-46-C6: human-reviewed promote INFERRED→ACTIVE; evidence: Linear CDT-52 ship comment + /spec check exit-0. |
| 2026-07-22 | CDT-54 / CDT-46-C8: Step 4.7 dual-copy hook-template gate retired/reduced — templates SoT; no release FAIL for missing package-tracked live hooks; D7 step order note updated. |
| 2026-07-14 | CDV-188: promoted Docs drift gate (D1–D8) from ideation-wave-2 DRAFT — deterministic checker, four check-ids, waiver token, Step 4.9 release wiring, mandatory bite-tests, scope boundaries vs SPEC-021/008/002. |
| 2026-07-13 | CDV-181 / SPEC-023: Release MUST skip-if-present — when `/release` is invoked with an explicit version and CHANGELOG already has that heading with a non-empty body, skip Step 2 generation and Step 3a prepend (no duplicate heading). Enables train M5c pre-write. |
| 2026-06-22 | Doc-IA pass: changelog target moved from `README.md` to a dedicated repo-root `CHANGELOG.md`. Release MUST now writes the new `### vX.Y.Z` section to `CHANGELOG.md` and the README only points to it. `skills/release/SKILL.md` Steps 2/3a/4/5 updated accordingly. |
| 2026-06-13 | AUDIT-P1-1B: anchored the managed-include drift-gate (the include-drift `check`, then python, ported to bash under CDT-615; shipped v0.32.0 in `skills/release/SKILL.md` Step 4.5) as a Release MUST — it was previously specced nowhere. Scoped it to managed-include regions only; clarified it does NOT cross-check AGENTS.md vs the emitted template (SPEC-005 distinctness). |
| 2026-04-09 | Path drift fix: corrected flavor preset directory from `skills/dev-team:council/flavors/` to `skills/council/flavors/` (filesystem path carries no `dev-team:` namespace prefix). No behavioral change. |
| 2026-04-09 | Refactored `/review-and-commit` to delegate to the council engine (SPEC-013) with `preset: diff-mode`. 5 specialists now loaded as flavor presets from `skills/council/flavors/`. Behavioral contracts (JSON schema, 80-confidence threshold, severity levels, no-hedging, file:line, concrete fixes) preserved as engine preset requirements. Added MUST NOT clause forbidding a parallel adversarial pipeline. |
| 2026-04-09 | Taxonomy resolution: reframed findings schema as diff-mode preset emission of SPEC-013's `finding[]` output shape; clarified spec-grep runs at diff-mode intake feeding Phase 1 (not a pre-Phase-1 hook); clarified optional report path triggers a post-engine copy of the canonical council report; forbade diff-mode from invoking Phase 7 feedback memory; recorded engine invariants apply to findings as to verdicts. |
| 2026-03-23 | Moved version format rules to SPEC-002. Clarified spec alignment check: grep changed paths against MUST requirements. Referenced SPEC-002 for version sync rules. |
| 2026-03-22 | Initial spec generated by /generate-specs |
## Cross-references

- SPEC-013: Adversarial Council Tribunal — engine that `/review-and-commit` delegates to via `preset: diff-mode`
- SPEC-002: Plugin Infrastructure — version sync rules, version format conventions
- SPEC-009: Ticket Workflow — orchestrate triggers review before PR creation
- SPEC-003: Agent Role System — QA agent has veto power that review-and-commit formalizes
- SPEC-008: Spec Management — review checks spec alignment
- SPEC-021: Skill-bash lint gate — content-class sibling; docs-drift owns structural doc drift only
- SPEC-023: Release Train Queue — multi-branch sequencer invokes `/release` with explicit assigned version; relies on skip-if-present for pre-written CHANGELOG headings
