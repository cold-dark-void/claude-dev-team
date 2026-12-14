---
name: release
description: |
    Use when releasing any version of this plugin — bump the version across every
    version surface CI checks (CHANGELOG.md, .claude-plugin/plugin.json,
    package.json), commit, tag, and push. Ensures the three version surfaces stay
    in sync — never skips one, and a mismatch halts at the Step 4.15 pre-commit
    gate. marketplace.json is not versioned (git-ref install channels).
---

# Release

Bumps the version on every version surface, then folds the release into a SINGLE
commit (the actual change + the version bump together), tags, and pushes.

**The version surfaces are three files** — `CHANGELOG.md` (the newest
`### vX.Y.Z` heading), `.claude-plugin/plugin.json` (`"version"`), and the root
`package.json` (`"version"`, the DSH bundle manifest). One declared version
drives all three; Step 4.15 refuses the fold when they do not agree (CDT-827).

This repo uses **one commit per release**: the work being released is usually
still uncommitted in the working tree when `/release` runs (HEAD sits on the last
tag). So this skill stages the changed source files *and* the version files into
one `fix:/feat: vX.Y.Z — <summary>` commit. It does NOT assume the work was
committed separately, and it does NOT create a standalone `chore: release` commit.

**Usage**: `/release [patch|minor|major|vX.Y.Z]`

## Step 0: Epic release=end precheck (CDT-141-C4)

**Before any version-file edit, commit, tag, or push**, hard-fail mid-epic
`/release` when durable epic state has `release_bump` set and seal is not done.

```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
STEP0=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/step0.sh)
bash "$STEP0" || exit $?
```

- **Halt** on exit 64: print `$STEP0`'s stderr as-is — detached HEAD, or a
  release=end epic/child guard failure (`epic <ID> is in release=end mode
  until seal (CDT-141)`). Do **not** edit `CHANGELOG.md` / `plugin.json` /
  `package.json`, do not commit/tag/push.
- **Halt** on exit 69: jq is missing while an epics dir exists at
  `$MROOT/.claude/epics` — print `$STEP0`'s stderr as-is, install jq, then
  re-run (nothing changed).
- **Allow** (exit 0): no ticket/epic ref resolves; the resolved ref does not
  match the epic/ticket-id charset; no `$MROOT/.claude/epics` dir; epic
  `release_bump` null/absent; or `sealed=true` (post-C5). C5 seal path may
  set `EPIC_ALLOW_SEAL_RELEASE=1` (passed through as env); the guard honors it
  only while the epic is seal-staged (`seal_stage` non-null), else exit 64.
- **Callout** (M16, warn-only): `$STEP0`'s stdout is the `gap-callout`
  output — print it as-is when non-empty; empty when all-complete / last
  remaining child / unknown. Not a SPEC-033 gate; never mixed into the
  64/69 halt message above. Land-no-release (`bump=master`) is out of scope
  for this callout.
- REF resolution inside `step0.sh` (first non-empty wins): `RELEASE_TICKET`
  / `EPIC_RELEASE_END` / `EPIC_ID` env, else derived from the branch
  (`feat/epic-<ID>` → `<ID>`; `feat/<ID>` → `<ID>`) or the worktree
  basename. `master`/`main` never derives a REF from the branch name, but
  an **explicit** env ref (e.g. `EPIC_RELEASE_END` set by the B.4 handoff)
  is still asserted even on `master` (CDT-141 C4).
- Guard reads **durable** `$MROOT/.claude/epics/<ID>/state.json` only —
  holds across resume sessions while mode is active. `MROOT` honors
  `EPIC_ROOT` when set, else the git-common-dir parent (same resolution as
  `skills/epic/epic-lib.sh`).

Then continue to Step 0.5.

## Step 0.5: Record ship-start SHA + tag snapshot (SPEC-010 H6, R2)

**Before any version-file edit, commit, tag, or push**, open ship window W
and take the D4 tag snapshot:

```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
SHIP_START_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/ship-start.sh)
bash "$SHIP_START_SH" || exit $?
```

- Ambient `SHIP_START_SHA` (end-state / train / orchestrate already opened W)
  wins when set — `ship-start.sh` honors it in place of `HEAD`; a bad
  ambient value halts (exit 64). Otherwise `HEAD` is the ship-start commit.
- The fence prints exactly three lines: `SHIP_START=<40hex>`,
  `TAG_SNAPSHOT=<abs path>`, `LAST_TAG=<tag or empty>`. Carry `SHIP_START`
  and `LAST_TAG` in session state (agent memory, not the skill text) into
  every later fence that needs them — re-set `SHIP_START=` and `LAST_TAG=`
  with the printed values rather than recomputing them. Do **not** carry
  `TAG_SNAPSHOT` the same way — every later fence re-derives it fresh (see
  the `--path` bullet below); never hardcode or reuse the printed path.
- `SHIP_START` is the sole `--since` value for `check-ship-history.sh` in
  this `/release` (SPEC-010 H1–H12 — cite, do not restate D1–D4). `LAST_TAG`
  drives Steps 1 and 2 (empty means a first release: full history, never an
  empty range).
- `TAG_SNAPSHOT` is the D4 tag-retarget baseline (advisor 6, R2): re-derive
  its path at Step 5.5 / Step 6 with `bash "$SHIP_START_SH" --path
  "$SHIP_START"` rather than hardcoding the path.
- Do **not** re-record after the fold commit (that would empty W).
- On any halt from this step forward: re-resolve PDH and run `ship-start.sh --clear`
  before stopping — the snapshot must not outlive an abandoned run — except
  a post-push dirty halt at Step 6, which keeps it for diagnosis. The
  next Step 0.5 also sweeps every other `tags-*.tsv` under this worktree's
  git dir.

Then continue to Step 0.6.

## Step 0.6: Install master bump-class hook

This repo ships `githooks/pre-commit` so `git commit` on `master` cannot land a
new unflagged `skills/<name>/SKILL.md` on a patch bump (the 1.7.37 class). Install if present:

```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
INSTALL_HOOKS=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/install-git-hooks.sh)
if [ -f githooks/pre-commit ] && [ -f "$INSTALL_HOOKS" ]; then
  bash "$INSTALL_HOOKS" || exit 1
fi
```

Feature branches are not gated (no version bump until `/release` on master).

Then continue to Step 1.

## Step 1: Determine new version

Read `.claude-plugin/plugin.json` to get the current `"version"` field.

Resolve the new version using these rules (first match wins):

1. **Explicit version in args** (e.g. `v0.14.0` or `0.14.0`) → use it directly
2. **Bump keyword in args** (`patch`, `minor`, or `major`) → compute from current version.
   FIRST run the CDT-655 pre-keyword guard — a keyword on a pre-release version refuses
   and the release halts for an explicit version:

   ```bash
   # Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
   PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
   PRE_KEYWORD_GUARD=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/refuse-pre-keyword.sh)
   bash "$PRE_KEYWORD_GUARD" "<keyword>" || exit 1
   ```

   On rc 1 the release **halts** — do NOT compute a version, bump the version
   surfaces, commit, tag, or push. `2.0.0-pre.1` + `patch` would compute the final
   `2.0.0` (SPEC-010 § Pre-release arc scheme P1) and cut the arc mid-flight — the
   CDT-628 failure.
   While the version carries a pre-release suffix, the only way forward is
   `/release <explicit-version>` (e.g. the next `2.0.0-pre.N`, or the final cut
   `2.0.0` when the arc completes).
3. **No args provided** → auto-detect from everything being released — BOTH
   commits since the last tag AND the current uncommitted changes:
   - `LAST_TAG` empty (first release) → `git log --oneline HEAD` (full
     history); else → `git log --oneline "$LAST_TAG"..HEAD` — committed
     since tag (`LAST_TAG` from Step 0.5)
   - `git status --short` and `git diff --stat HEAD` — uncommitted work (usually the bulk)
   - Apply the `AGENTS.md` ladder verbatim: "**patch** — fixes, rule corrections, test hardening, and internal policy amendments. Nothing a user would experience as a new capability; the surface stays compatible. **minor** — a significant, "proud" change worth headlining: a new command surface, a new user-visible default, or a capability the team would announce. Still compatible with the current major line. **major** — monumental or incompatible: an arc-level rewrite (the control-plane arc, CDT-628, is the precedent), a break of install/update contracts, or anything that forces migration." The ladder's opt-in line, quoted verbatim from `AGENTS.md`: "New opt-in flags with unchanged defaults = patch." A `feat:` commit subject alone does **not** force minor — judge the actual change, not the prefix.
   - Tell the user what you chose and why (e.g. "Auto-detected **patch** — hardening, no new feature")

Version format: no `v` prefix in files, `v` prefix for git tag and changelog heading.

### Feature-line versioning (multi-PR arcs)

The AGENTS.md rule governs **independent** feature changes: a new user
surface or a default-behavior change is minor; everything else — including a
bare `feat:` subject with no new surface and no default-behavior change — is
patch. When a planned feature ships across several sequential releases (a
multi-PR arc tracked by a single spec), you **MAY** hold the entire arc under
one minor line:

- The **first** release in the arc opens the minor (e.g. SPEC-019 PR1 →
  0.37.0) — it is the increment that actually earns minor under the
  AGENTS.md rule.
- Subsequent increments of the **same** arc take **patch** bumps via an explicit
  `/release patch`, even though they add capability. A **new** unflagged
  `skills/<name>/SKILL.md` is always a new Surface and **MUST** be minor or
  major (bump-class gate); feature-line patch is same-surface only.
- **Keep the `feat:` commit prefix** on those increments — the subject describes
  the change honestly; the patch bump reflects the feature-line policy, not a
  downgrade of the change to a fix. Do **not** relabel feature increments as `fix:`.
- A **new** unflagged `skills/<name>/SKILL.md` is never a feature-line patch (bump-class gate).
  If a new Surface was already tagged as a patch: fold into the minor, delete
  the patch tag, retag, force-push. Do not leave the false patch in history.
- Passing nothing (`/release`) auto-detects on the actual change under the
  AGENTS.md rule, not the commit prefix: a same-surface increment with no
  default-behavior change auto-detects **patch** on its own merits. Opening a
  new minor line still needs an explicit `minor` (or a genuine new Surface /
  default-behavior change) — it is never automatic just because the commits
  say `feat:`.

**Worked example** — SPEC-019 shipped entirely under the 0.37 line:
`0.37.0` (PR1 wrapper) → `0.37.1` (PR2 orchestrate integration) →
`0.37.2` (OS-leash) → `0.37.3` (/local-do), all `feat:`, all patches.

### Pre-release arc scheme (CDT-633)

Control plane Option C+ (CDT-626) rules that the whole Control plane arc ships as
pre-releases. SPEC-010 § "Pre-release arc scheme" is the single source of truth for
that policy; this section is the `/release` run-book. Cite it — do not restate P1.

1. **Pass the version explicitly.** Run `/release 2.0.0-pre.2`. Step 1 rule 1 uses
   it verbatim, and the Step 1 "Version format" rule applies: `plugin.json` carries
   `2.0.0-pre.N` (no `v`); the git tag and the `CHANGELOG.md` heading carry
   `v2.0.0-pre.N`. Auto-detect and the bump keywords never compute a pre version —
   `patch` on `2.0.0-pre.1` reads as the final `2.0.0`. Do not cut a plain `X.Y.Z`
   release while the arc is open.
2. **Sequences.** `skills/release/check-bump-class.sh` (Step 4.11) enforces all
   four rows and adds no new class string — a pre pair takes the core's line class:

   | Pair | Verdict |
   |------|---------|
   | `2.0.0-pre.1 → 2.0.0-pre.2` (pre → pre, same core, upward) | allowed → `major` |
   | `2.0.0-pre.2 → 2.0.0-pre.1` (pre downgrade) | invalid |
   | `2.0.0 → 2.0.0-pre.1` (final → pre, same core) | invalid |
   | `2.0.0-pre.9 → 2.0.0` (pre → final) | allowed → `major` |

   A move to a different core classifies numerically: `1.28.9 → 2.0.0-pre.1` is
   `major`.
3. **Regenerate `SECURITY.md` once.** The first pre tag is a major-class bump, so
   the Step 4.11 pre-gate needs the supported-versions table. Run Step 3d once, with
   the pre version as the argument: `gen-supported-versions.sh --write 2.0.0-pre.1`.
   The generator strips the suffix and tracks the core minor, so the row stays
   `| 2.0.x | Yes |`. That one write covers the whole series — a later pre release
   stages no `SECURITY.md` change.
4. **Heading, subject, and tag must agree exactly.** `push-release.sh` (Step 6) and
   `check-ship-history.sh` (Step 5.5) D2-compare the **full** tag version, `-pre.N`
   included. So the arc fold is `### v2.0.0-pre.2` +
   `feat: v2.0.0-pre.2 — <lead>` + tag `v2.0.0-pre.2`. Derive the subject with
   `lead-summary.sh` as in Step 5 — it accepts the suffix. `+build` metadata is the
   only part dropped before the compare. The tag/push sequence itself is unchanged
   (Step 6, R3).
5. **`stable` stays put.** The `stable` install channel (Step 3c) stays at the last
   1.x final release for the whole arc; a pre-release never moves it. Pre-releases
   ride `master`, which `dev-team-edge` installs.
6. **Cut the final when the arc completes.** Release `2.0.0` (pre → final) and tag
   `v2.0.0`. That cut retires the pre series, fast-forwards `stable`, and resumes
   plain `X.Y.Z` releases.

## Step 2: Generate changelog entry

**Do NOT ask the user for a description.** Auto-generate it from the actual
changes being released — which include uncommitted working-tree changes, not just
committed history:

1. Gather the full change set:
   - `git diff --stat HEAD` and `git status --short` — uncommitted work (usually the bulk)
   - `LAST_TAG` empty (first release) → `git log --oneline --no-merges HEAD`
     (full history); else → `git log --oneline --no-merges "$LAST_TAG"..HEAD`
     — anything already committed since the last tag (exclude `chore: release`
     commits)
2. Read the actual diffs of changed files as needed to describe them accurately — do not infer from filenames alone.
3. Write the changelog as a bulleted Markdown list — one `- **bold summary** — detail` line per meaningful change, grouping granular edits.
4. Match the style of existing changelog entries in CHANGELOG.md (bold lead, concise but specific).

"Nothing to release" applies only when `LAST_TAG` is set, the range gathered
above is empty, AND the working tree is clean (`git status --short` empty).
Then tell the user "Nothing to release — working tree clean and no commits
since last tag" and stop. A tagless (first) release is never "Nothing to
release" — it always has the full history to describe.

### Skip-if-present (explicit version only)

If the resolved version came from an **explicit** version arg (Step 1 rule 1)
AND `CHANGELOG.md` already has `### vX.Y.Z` or `### X.Y.Z` (normalize: strip
optional leading `v` for compare) with ≥1 non-empty bullet/body line under it
before the next `### ` heading:

- Do NOT regenerate bullets; use the existing body as the changelog content
  for the commit-summary derivation in Step 5.
- Skip the "generate new entry" work; jump to Step 3 (which will also
  skip-if-present for 3a).

If the heading exists but body is empty → treat as missing (generate as usual).
If version was auto-detected or bump-keyword → never skip (always generate).

Used by the release train (SPEC-023): train M5c pre-writes the assigned-version
heading; `/release <assigned_version>` verifies rather than duplicates.

## Step 3: Bump every version surface

One declared version (Step 1) drives the whole list below — bump **all three**
version surfaces (3a honors Step 2's skip-if-present); Step 4 verifies they match
and Step 4.15 gates the fold on it:

- `CHANGELOG.md` — the newest `### vX.Y.Z` heading (`v` prefix)
- `.claude-plugin/plugin.json` — `"version"` (no `v` prefix)
- `package.json` (repo root) — `"version"` (no `v` prefix)

If the host classifier refuses one of these edits, use the fallback in 3e — do not touch permissions.

### 3a. `CHANGELOG.md`
If skip-if-present matched in Step 2: verify the heading exists with a non-empty
body; do **not** prepend a second section for the same version.

Else: add a new `### vX.Y.Z` section at the top of the changelog — directly under the
file's header block, above the previous version's section:
```markdown
### vX.Y.Z
- <changelog entries>
```
The changelog lives in `CHANGELOG.md`, **not** `README.md` — the README only carries a
pointer to it. Do not re-add changelog entries to the README. (The README may still change
in a release if you altered the command index or other front-page content; stage it as a
normal source file in Step 5, not as the changelog target.)

### 3b. `.claude-plugin/plugin.json` and `package.json`

Update the `"version"` field in **both** JSON files to the new version string —
no `v` prefix in either. `package.json` is the DSH bundle manifest: the v2.9.36
fold bumped only `plugin.json`, so `package.json` lagged and CI failed
`dsh/dsh-test.sh`'s `bundle version matches .claude-plugin/plugin.json`
assertion (SPEC-010 `### CDT-827`). `marketplace.json` is not on the list.

### 3c. `.claude-plugin/marketplace.json` — do **not** set a version field

Install channels pin via `source.ref` (`stable` / `master`). Do **not** reintroduce
`plugins[].version`. Description sync with `plugin.json` remains a docs-drift concern
(`manifest-desc`), not a release version step.

### 3d. `SECURITY.md` — regenerate the supported-versions table

The supported-versions table is derived, never hand-written (CDT-296 / 10 E9).
After Step 3a/3b set the new version, regenerate the section. Resolve the
generator through the plugin root already held in `$PDH` (Step 0.6 stanza), then
run it with `--write`:

```
bash "$PDH/skills/plugin-dir.sh" file skills/release/gen-supported-versions.sh
bash <printed-path> --write
```

With no version argument the generator reads the just-bumped `plugin.json`;
`--write` rewrites only the `## Supported Versions` section. The docs-drift
`security-versions` check fails the release when the table lags `plugin.json`,
so this step is not optional.

Stage `SECURITY.md` in Step 5 with the version surfaces. If `--write` produced no
diff, stage nothing. On a minor or major bump the bump-class pre-gate
(Step 4.11) fails closed when the table lags the new minor.

### 3e. Classifier-refusal fallback (manual copy; CDT-608)

The host auto-mode classifier can refuse a Step 3a / 3b edit of a version surface —
`CHANGELOG.md`, `.claude-plugin/plugin.json`, or `package.json` — even with the
scoped allows
(`Edit(/CHANGELOG.md)`, `Edit(/.claude-plugin/plugin.json)`, `Edit(/package.json)`) that
`/setup orchestration` seeds (SPEC-005 `### CDT-608`). A `/setup orchestration`
live self-edit probe that refuses prints this same block. When such an edit is
refused:

1. **Retry the refused `Edit` / `Write` exactly once.** No second retry.
2. On the refusal after that single retry, write the intended content to a scratch
   file under `"${TMPDIR:-/tmp}/"` with Bash and move it into place. Run the fence
   once per refused file:

```bash template
# Fresh shell. TARGET = the refused version-surface file.
TARGET=".claude-plugin/plugin.json"   # or: CHANGELOG.md, package.json
SCRATCH=$(mktemp "${TMPDIR:-/tmp}/release-version-surface.XXXXXX") \
  || { echo "release: cannot create scratch file" >&2; exit 1; }
cat > "$SCRATCH" <<'EOF'
<the full intended content of the file — regenerated, never a partial patch>
EOF
cp "$SCRATCH" "$TARGET" || { echo "release: copy into $TARGET failed" >&2; exit 1; }
rm -f "$SCRATCH"
echo "release: $TARGET written via manual-copy fallback"
```

3. Verify the version surfaces (Step 4) before you commit — the fallback is only
   done when all three surfaces carry the identical new version.
4. Record the refusal in the release output:
   `version-surface edit: classifier fallback used (<file>)`.

**Never** write `.claude/settings.local.json` — at runtime, as a "fix", or to widen
permissions — to get past a refusal. `/setup orchestration` owns the scoped allows
(SPEC-005); hand-editing settings to clear a classifier refusal is a FAIL.

## Step 4: Verify every version surface matches

Confirm the version string is identical in all three version surfaces:
- `CHANGELOG.md` changelog heading (`### vX.Y.Z`)
- `.claude-plugin/plugin.json` `"version"` field
- `package.json` root `"version"` field

If any mismatch: fix before proceeding. Step 4.15 runs the machine check for all
three (`check-version-surfaces.sh`) and refuses the fold on drift.

## Step 4.5: Include drift-check (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file skills/agent-memory/sync-includes-check.sh)
bash "$X" check
```

If it exits non-zero, one or more managed include regions have drifted from their canonical partials (`skills/agent-memory/protocol.md` — the 7-agent `## Persistent Memory` block; `skills/agent-memory/cortex-load.md` — the debug/refactor tiered-cortex block). **Do NOT commit or tag.** Fix the drift first (re-expand the drifted region to match its partial via `bash "$X" apply`), then re-run until it exits 0.

## Step 4.6: Council template-variable drift-check (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/check-template-vars.sh)
bash "$X"
```

If it exits non-zero, the council template-variable contract has drifted: the council body (`skills/council/phases-*.md`, `reference.md`) substitutes a variable set that no longer matches a prompt's authoritative `## Variables` table (a dead substitution or a literal `{{VAR}}` leak into the spawned subagent, per SPEC-013). **Do NOT commit or tag.** Fix the council body (and/or the prompt's `## Variables` table) so each covered prompt's substituted set exactly equals its declared set, then re-run until it exits 0. (Covered: claim-extractor, investigator, cross-reviewer, phase4-brief, judge. Nothing is deferred — the former prosecutor/advocate templates were merged into phase4-brief.)

## Step 4.7: Hook-template hygiene gate (pre-commit gate)

Hook bodies SoT = fenced templates in `skills/init-orchestration/SKILL.md` only
(SPEC-002/SPEC-005; CDT-54). Live `.claude/hooks/*.sh` are **generated** by
`/setup orchestration` (not package product; dual-copy retired).

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file skills/init-orchestration/check-hook-templates.sh)
bash "$X"
```

Template-internal only: each managed hook must have an extractable fenced bash
body after its "create `.claude/hooks/<name>.sh` with this content:" marker, a
bash shebang, and pass `bash -n`. **Does not** require package-tracked live
hooks — missing/stale `.claude/hooks/` is not a release FAIL.

If it exits non-zero, fix the named template in `skills/init-orchestration/SKILL.md`
(marker/fence/shebang/`bash -n`), then re-run until exit 0. Covered:
task-completed, stop-review, memory-capture, bash-compress, precompact-rescue,
rescue-pointer, friction-capture. Regenerate consumer/dev live hooks via
`/setup orchestration`.

## Step 4.8: Skill-bash lint (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file skills/skill-lint/check-skill-bash.sh)
bash "$X"
```

If it exits non-zero, a fenced bash block contains a known prompts-as-code defect
(C1–C10, where C7 is reserved — see skills/skill-lint/SKILL.md). **Do NOT commit or tag.** Fix or waive
(`# lint-ok: <id>` only if proven safe; C10 cannot be waived), re-run until exit 0.
(Covered: skills/**/*.md excl. skill-lint/fixtures/, agents/**/*.md, AGENTS.md; SPEC-021.)

## Step 4.9: Docs-drift check (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file skills/docs-drift/check-docs-drift.sh)
bash "$X"
```

If it exits non-zero, structural documentation has drifted (cmd-index, agent-roster,
docs-hub, or manifest-desc — see skills/docs-drift/SKILL.md; SPEC-010 D1–D8).
**Do NOT commit or tag.** Fix the drift (or waive with `<!-- drift-ok: <check-id> -->`
where allowed), re-run until exit 0.

## Step 4.10: Smoke-harness gate (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file tools/smoke/run.sh)
bash "$X"
```

If it exits non-zero, one or more Surfaces (skills, or engine scripts) failed to
load — frontmatter unparseable, missing `name`/`description`, or a bash block that does not
parse. **Do NOT commit or tag.** Print the `FAIL` lines for the user, fix the broken Surface,
then re-run until exit 0. Contract lives in SPEC-030.

## Step 4.11: Bump-class gate (new Surface)

A newly added `skills/<name>/SKILL.md` whose frontmatter carries no
`user-invocable: false` requires `plugin.json` to bump **minor or major**.
Patch (or unchanged) is a hard fail — this is the 1.7.37 class of defect.

```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_BUMP=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-bump-class.sh)
bash "$CHECK_BUMP" || exit 1
```

Non-zero → **Do NOT commit, tag, or push.** Bump minor (or major) and re-run.
Edits to existing skills, a skill flagged `user-invocable: false`, and a
sub-doc under `skills/<name>/` do not trip the gate.

On a minor or major bump the gate also checks the `SECURITY.md`
supported-versions table (Step 3d). A stale or missing table fails the
release even with no new Surfaces.

## Step 4.12: PDH stanza harness gate (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file skills/plugin-dir-test.sh)
bash "$X"
```

If it exits non-zero, the SPEC-002 bootstrap stanza's fallback branches no longer
resolve, a `skills/`/`agents/` site reintroduced a bare
`sort -V | tail` version pick, or the canonical stanza is no longer extractable
from SPEC-002 (vacuous-gate guard). **Do NOT commit or tag.** Fix and re-run
until exit 0. Contract lives in SPEC-002 ("Locating `plugin-dir.sh` itself").

## Step 4.13: All-suites gate (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
X=$(bash "$PDH/skills/plugin-dir.sh" file tools/run-all-tests.sh)
bash "$X" --jobs 8
```

If it exits non-zero, one or more test suites failed or timed out. **Do NOT commit or
tag.** Print the `FAIL`/`TIMEOUT` lines and their `    |` tails, fix the suite, or, only
for a suite measured red in CI, add a reasoned entry to `tools/test-quarantine.txt`, then
re-run until exit 0. `QUARANTINED` and `PASS` plus a `warn:` line do not block. Contract
lives in SPEC-030 R1–R17.

## Step 4.14: Control-plane VERSION gate (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above; re-set LAST_TAG with the Step 0.5 value (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_CP_VER=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-control-plane-version.sh)
# LAST_TAG is the Step 0.5 value; re-set it here with the printed value. A
# tagless first release prints it empty.
LAST_TAG="<Step 0.5 LAST_TAG>"
if [ -z "$LAST_TAG" ]; then
  echo "cp-version: no previous release tag — skip (tagless first release)"
else
  bash "$CHECK_CP_VER" --against "$LAST_TAG" || exit 1
fi
```

Gate: a change set that touches `control-plane/` code — any path under
`control-plane/` other than `control-plane/VERSION` — requires a strictly
greater `control-plane/VERSION` in the worktree. The service directory owns its
own version: `control-plane/VERSION`, never `.claude-plugin/plugin.json`.

Non-zero → **Do NOT commit, tag, or push.** Bump `control-plane/VERSION` above
the value the gate prints, stage it, and re-run until exit 0. A plugin-only
release (no `control-plane/` path in the change set) and a service-only release
(only `control-plane/VERSION` changed) both pass. The gate fails closed when
`control-plane/VERSION` is missing or unparseable on either side while
`control-plane/` code changed. When `LAST_TAG` is empty the step prints one skip
line and continues. Contract lives in SPEC-010 `### CDT-692`; the release train
(SPEC-023 M7/M10) inherits this gate by driving `/release` and carries no copy
of the logic.

## Step 4.15: Version-surface consistency gate (pre-commit gate)

Run:
```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_VERSION_SURFACES=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-version-surfaces.sh)
bash "$CHECK_VERSION_SURFACES" || exit 1
```

Gate: the newest `### vX.Y.Z` heading in `CHANGELOG.md`, the
`.claude-plugin/plugin.json` `"version"` field, and the root `package.json`
`"version"` field MUST all carry one version — the changelog heading's leading
`v` is the only allowed difference. The checker is node-free on purpose:
`dsh/dsh-test.sh` requires `node` and skips (exit 77) without it, which would
gate this step fail-open; that script is unchanged and stays the CI backstop.

Non-zero → **Do NOT commit, tag, or push.** Bump the surface(s) the gate names in
Step 3 and re-run until exit 0. The gate fails closed on a missing, unreadable,
or unparseable version on any surface, so a release with no root `package.json`
refuses here. Contract lives in SPEC-010 `### CDT-827`; the release train
(SPEC-023) inherits this gate by driving `/release` and carries no copy of the
logic.

## Step 5: Commit (one folded commit)

Stage the version files **and the actual changed source files** — everything being
released goes into a single commit:
```bash template
git add CHANGELOG.md .claude-plugin/plugin.json package.json
git add <the source files this release changes>   # e.g. README.md, agents/, skills/
# marketplace.json only if this release actually changed descriptions/refs — not for version
```
Then check `git status --short`: confirm nothing intended is left unstaged and that
no unrelated/untracked files were swept in.

### Staged-path hard gate (SPEC-010 S7; CDT-189)

**After** intentional `git add` above, **before** `git commit`: run the fail-closed
index allowlist. Do **not** reimplement the gate in prose — call the script.

```bash template
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_STAGED=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-staged-paths.sh)
# --intended = every path this release intentionally staged (same set as the git add
# above). Prefer listing the version surfaces explicitly; the script always allows
# them even if omitted. Product paths are required for pass when staged.
# Multi-ticket ships only: append --allow-extra PATH [PATH...] for extra product paths.
bash "$CHECK_STAGED" \
  --intended CHANGELOG.md .claude-plugin/plugin.json package.json \
             <the source files this release changes>
# e.g. multi-ticket: bash "$CHECK_STAGED" --intended ... --allow-extra other/ticket/file.md
```

- **Exit 0** — staged ⊆ allowed; proceed to commit.
- **Non-zero** (exit 1 foreign path(s), or 64 usage) — **hard-stop**. Print the
  script's stderr as-is. **Do NOT commit, tag, or push.** Fix the index (unstage
  foreign paths or add legitimate paths to `--intended` / `--allow-extra`) and
  re-run the gate until exit 0. The script never mutates the index.
- **`--allow-extra PATH...`** — intentional multi-ticket / multi-arc ships only;
  admits additional staged paths beyond this ticket's product set. Do not use it
  to paper over accidental staging.
- **Service-directory paths (CDT-628-C1)** — a service-only release stages its
  `control-plane/` paths (for example `control-plane/VERSION`) and passes them
  in `--intended` exactly like product paths (SPEC-010 S7). The gate's
  exact-strings predicate is unchanged: a service path that was staged but not
  declared is still a foreign path and hard-stops the release. The
  `control-plane/` directory is never part of the plugin product set — do not
  stage it on a plugin-only release.

Commit the fold with a type-prefixed subject. Derive the summary from the
staged CHANGELOG lead — do **not** hand-write it. No `chore: release`. No
prose body.

```bash template
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
LEAD_SUMMARY=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/lead-summary.sh)
LEAD=$(bash "$LEAD_SUMMARY" --cached X.Y.Z) || { echo "release: CHANGELOG lead missing for vX.Y.Z" >&2; exit 1; }
SUBJECT="<feat|fix>: vX.Y.Z — $LEAD"
bash "$LEAD_SUMMARY" --check --cached X.Y.Z "$SUBJECT" || exit 1
git commit -m "$SUBJECT" \
  -m "Co-Authored-By: <Agent-or-Model> <noreply@…>"
```

- Non-zero `--check` → **Do NOT commit, tag, or push.** Print the helper
  output as-is (includes `D2:` and the expected subject).
- **Shipped tickets ride the subject (CDT-825)** — when the `### vX.Y.Z`
  CHANGELOG lead bullet names the shipped tickets, end both that lead bullet and
  the fold subject with the ticket list `(slug, …)`. The `--check` gate refuses a
  subject whose summary omits an id the lead names (exit 1, names every missing
  slug) — **Do NOT commit, tag, or push.** The CDT-812 shipped close leg
  (SPEC-044 `### CDT-812` AC1b) reads that subject on the default branch, so a
  subject that omits the id leaves the run never reading Shipped (the v2.9.34 /
  `f6353ca8` defect). A release that ships no ticket names none — the lead's slug
  list is the ship scope (the CHANGELOG is the source of truth).
- **Author the lead so the list survives (CDT-825)** — the lead bullet must END
  with the list, inside its bold span. `lead-summary.sh` D2 normalization cuts the
  lead at its **first** ` — `, so an inner ` — ` before the list cuts the list out
  of the normalized lead; the gate then refuses until the lead names the list
  after its last ` — `. Write `- **<summary> (CDT-X, CDT-Y)** — detail`, never
  `- **<summary> — <tail> (CDT-X)** — detail`.
- `feat:` for feature releases, `fix:` for fixes/hardening — match the bump from Step 1.
- Em-dash (`—`) between version and summary, not a hyphen.
- **Honest identity** — name the agent/model actually performing the release. Do **not** hardcode Claude/Anthropic when the agent is something else (e.g. Grok, Codex, a human). Examples:
  - `Co-Authored-By: Grok <noreply@x.ai>`
  - `Co-Authored-By: Claude <model> <noreply@anthropic.com>` (model-agnostic Claude form for consumer templates)
- The CHANGELOG carries the detail; the commit subject stays one line.

After the fold commit succeeds, continue to Step 5.5 **before** tagging.

## Step 5.5: Ship-history cleanliness gate (SPEC-010 H5–H10; CDT-188)

**Mandatory** — **after** Step 5 fold commit, **before** Step 6 `git tag` +
push, and again **after** the local tag exists (include the new tag in W).
Not optional: SPEC-010 H6.2 requires the pre-tag run so a prior dirty W halts
before a tag is ever created. Cite SPEC-010 H — **do not** restate D1–D4
here. Resolve the checker install-aware (plugin-dir); carry PDH from the
file's stanza fence in this fence (skill-lint C1).

```bash template
# Fresh shell — carry PDH from the stanza fence above; re-resolve SHIP_START (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_SHIP=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-ship-history.sh)
SHIP_START_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/ship-start.sh)
# SHIP_START from Step 0.5 (or ambient SHIP_START_SHA). Fail closed if missing.
SHIP_START="${SHIP_START:-${SHIP_START_SHA:-}}"
[ -n "$SHIP_START" ] || { echo "release: SHIP_START unset — re-run Step 0.5" >&2; exit 64; }
TAG_SNAPSHOT=$(bash "$SHIP_START_SH" --path "$SHIP_START")
# Pre-tag (mandatory H6.2): catch prior dirty in W before creating the tag.
# After local tag: Step 6 re-runs this same checker with --expect-tag
# vX.Y.Z=$(git rev-parse HEAD) so D4 has a pin (own fence there, not a
# comment here — review r1 N2).
bash "$CHECK_SHIP" --since "$SHIP_START" --tag-snapshot "$TAG_SNAPSHOT"
```

- **Exit 0** — clean; proceed to tag.
- **Exit 1 (dirty)** — print the script's evidence as-is (includes exact token
  `history dirty — rewrite needed`). **Do NOT** claim release success, set
  Linear/backlog Done, or print a ship-success line.
  - **Autopilot / `AUTOPILOT_ON` / end-state context (H8):** **halt** with the
    exact phrase `history dirty — rewrite needed` plus H3 evidence. MUST NOT
    silent force-push, amend, retag, or force-push. Leave refs as-is.
  - **Interactive (H7):** print dirty evidence; propose a rewrite plan (which
    commits to fold, which tags to move); **require explicit user confirm**
    before any `git rebase` / `git commit --amend` / tag delete+recreate /
    a force-push (`--force-with-lease`). On decline or no answer → halt;
    leave refs unchanged. After a confirmed rewrite: re-take the tag
    snapshot the same way (`SHIP_START_SHA="$SHIP_START" bash
    "$SHIP_START_SH"`, same key, fresh content), then re-run the checker
    until exit 0, then continue (H10 linearize-before-tag when still
    pre-push).
- **Exit 64, usage / unresolvable `--since`** — hard-stop; fix invocation.
- **Exit 64 naming `--tag-snapshot`** (the checker's own message: `unreadable
  --tag-snapshot: FILE` — Step 0.5 never ran this session, or its snapshot
  was already `--clear`ed): **fail closed. Never silently re-take.**
  - **Autopilot / `AUTOPILOT_ON` / non-interactive:** halt immediately.
    Print `release: tag snapshot missing — Step 0.5 did not run in this
    release; halting (nothing tagged)`, then stop with a non-zero exit. Do
    **not** re-take the snapshot, tag, push, or claim success.
  - **Interactive:** print that same reason, then ask the user. Only on an
    explicit `y` re-take it with `SHIP_START_SHA="$SHIP_START" bash
    "$SHIP_START_SH"` (same key, fresh content) and re-run until exit 0. On
    decline or no answer → halt exactly like autopilot.
  - `ship-start.sh` never deletes `TAG_SNAPSHOT` itself between Step 0.5 and
    Step 6 on the normal path — the file is removed only by `--clear`
    (Step 0.5's own "on any halt" cleanup, or Step 6's post-push clear
    below). A missing file here means Step 0.5 genuinely did not run (or
    already cleared), not an accidental mid-run deletion.
- Prefer **not** pushing tags until clean (H5/H10). If push already happened
  and the re-check is dirty → still H7/H8 halt; never silent repair.

## Step 6: Tag and push

**Only after Step 5.5 is clean (or interactive rewrite re-checked clean):**

```bash
git tag vX.Y.Z
```

**Immediately after the local tag, before push** — re-resolve PDH fresh and
re-run Step 5.5's checker with `--expect-tag` so D4 has a pin on the tag
just created:

```bash template
# Fresh shell — carry PDH from the stanza fence above; re-resolve SHIP_START (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_SHIP=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-ship-history.sh)
SHIP_START_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/ship-start.sh)
# SHIP_START from Step 0.5 (or ambient SHIP_START_SHA). Fail closed if missing.
SHIP_START="${SHIP_START:-${SHIP_START_SHA:-}}"
[ -n "$SHIP_START" ] || { echo "release: SHIP_START unset — re-run Step 0.5" >&2; exit 64; }
TAG_SNAPSHOT=$(bash "$SHIP_START_SH" --path "$SHIP_START")
bash "$CHECK_SHIP" --since "$SHIP_START" --tag-snapshot "$TAG_SNAPSHOT" \
  --expect-tag "vX.Y.Z=$(git rev-parse HEAD)"
```

Dirty (exit 1) → H7/H8; **do not push**, do not claim success. Exit 64 —
see the fail-closed `--tag-snapshot` handling under Step 5.5 (same rule
applies here: never silently re-take on autopilot; interactive asks first).

When clean, push the branch and the tag atomically through `push-release.sh`
— the SKILL text itself never types the push command:

```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
PUSH_RELEASE=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/push-release.sh)
bash "$PUSH_RELEASE" --tag vX.Y.Z
```

**If the push fails** (sandbox restrictions or a rejected non-fast-forward):
`push-release.sh` leaves the remote unchanged (`--atomic`) and prints the
command to run by hand on stderr. Show the user that same command by
re-running with `--print` and relaying its stdout verbatim — never retype
the push command yourself. Fresh shell, so re-resolve PDH / `PUSH_RELEASE`
the same way:

```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
PUSH_RELEASE=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/push-release.sh)
bash "$PUSH_RELEASE" --tag vX.Y.Z --print
```

Confirm with: `git log --oneline -3` and `git tag --list 'v*' | tail -3`

**After a successful push** — re-resolve PDH fresh and re-run the same
checker once more (post-push), before clearing anything. This is the check
the Success-claim rule below actually names; it is not skipped and it is
not omitted from `--tag-snapshot`:

```bash template
# Fresh shell — carry PDH from the stanza fence above; re-resolve SHIP_START (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
CHECK_SHIP=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/check-ship-history.sh)
SHIP_START_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/ship-start.sh)
SHIP_START="${SHIP_START:-${SHIP_START_SHA:-}}"
[ -n "$SHIP_START" ] || { echo "release: SHIP_START unset — re-run Step 0.5" >&2; exit 64; }
TAG_SNAPSHOT=$(bash "$SHIP_START_SH" --path "$SHIP_START")
bash "$CHECK_SHIP" --since "$SHIP_START" --tag-snapshot "$TAG_SNAPSHOT" \
  --expect-tag "vX.Y.Z=$(git rev-parse HEAD)"
```

**Exit 0** — proceed to clear the snapshot below, then claim success.
**Exit 1 (dirty)** — H7/H8; the push already happened, so this is
after-the-fact detection, not prevention: do **not** clear the snapshot
(leave it for diagnosis), do **not** claim success or set Linear/backlog
Done. Follow H7/H8 (interactive rewrite + re-check, or autopilot halt);
`ship-start.sh --clear` only once a subsequent re-check of this same step
is exit 0. **Exit 64** — same fail-closed `--tag-snapshot` handling as
Step 5.5.

**Only after the post-push check above is exit 0**, clear the tag snapshot
(the ship window is closed):

```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
SHIP_START_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/release/ship-start.sh)
bash "$SHIP_START_SH" --clear
```

**Success claim:** only after the post-tag check (pre-push) AND the
post-push check above are both exit 0. Do not claim release success, set
Linear/backlog Done, or print a ship-success line before the post-push
check has run and passed.

## Step 6.5: Fold status sweep (post-push, non-fatal)

A fold bundles several tickets, but nothing so far closed their local backlog
files or non-primary child Linear issues — status drift every ship. After the
post-push check is exit 0, sweep the shipped fold: collect the ticket IDs/slugs
named by the fold (commit subject's trailing `(slug, …)` list + the matching
`### vX.Y.Z` CHANGELOG entry) and, for each, close the local write-through item
via the one tested close verb (`skills/backlog/close.sh`, SPEC-009) — a
version+commit footer rides along. This step is **outside the gate path** and
**non-fatal**: a sweep failure MUST NOT fail the release — log and continue.

```bash
# Fresh shell — carry PDH from the stanza fence above (SPEC-021 C1)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
SWEEP=$(bash "$PDH/skills/plugin-dir.sh" file skills/backlog/fold-sweep.sh)
# Fold = HEAD (the Step 5 commit pushed in Step 6); backlog root = $MROOT default.
if [ -n "$SWEEP" ] && [ -f "$SWEEP" ]; then
  bash "$SWEEP" --commit "$(git rev-parse HEAD)" || true
else
  echo "fold-sweep: engine missing — skip (non-fatal)"
fi
```

- **Linear (SPEC-009 posture — best-effort):** for every `linear-close: <ID>`
  line the sweep prints, mark that Linear issue **Done** via MCP. Unreachable
  or erroring MCP: print one line `Linear unreachable — local close only.`
  and continue — the local write stands; never block or retry-loop.
- **Idempotent:** already-closed item files are skipped without writes (and
  without a second Linear close); slugs with no local item file are skipped
  with one stderr line. The engine never writes tracker files itself and
  never stages them (SPEC-009 write integrity).
- Never fatal, never a re-gate: do not retag, re-push, or re-run any Step 4–6
  gate because of a sweep result. `/wrap-ticket` Step 5.5 runs the same sweep
  for its ticket (`--find-fold <TICKET-ID>`) — same engine, no forked path.
