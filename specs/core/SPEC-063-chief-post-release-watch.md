# SPEC-063: Chiefd Post-Release Watch — CI Watch, Cancelled-Job Rerun, Release Hygiene, Plugin Update, and Self-Deploy

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-22

**Covers**: `control-plane/chief/releasewatch.go` (new), `control-plane/chief/cdt861_*_test.go` (new), `control-plane/chief/halts.go` (watch pass), `control-plane/chief/board.go`, `control-plane/chief/boardcache.go`, `control-plane/chief/recovery.go` (episode row and question projection), `control-plane/chief/chief.go`, `control-plane/chief/seams.go` (`gh`, plugin CLI, `setup.sh` deploy spawn/log seam, `installed_plugins.json`, checkout seams), `control-plane/chief/actions.go` (suspend/resume for the deploy leg), `control-plane/chief/api.go`; `control-plane/cmd/chiefd/main.go`; `control-plane/cmd/chiefd/web/app.js` + `control-plane/cmd/chiefd/web_test.go` (post-release words and closed-map pins); `control-plane/chief/cdt908_*_test.go` and `control-plane/test-cdt908-self-deploy.sh` (CDT-908 deploy-leg lane); `control-plane/test.sh` (suite entry); `skills/control-plane/setup.sh` and `skills/control-plane/units.sh` tool resolution only (CDT-908: what `setup.sh` needs to run without a login shell). Unchanged: `skills/control-plane/setup.sh` manual-install behavior and flags, `skills/control-plane/SKILL.md` (manual-install behavior), `.github/workflows/smoke.yml` (CI workflow). `docs/internal/control-plane/record-ownership.md` gains no new record path: the episode is journal row 12 and the page uses row 15; the deploy log lives under the git-ignored `.claude/runs/chief/deploy/`.

---

## Overview

After every release the driver checks hygiene and CI by hand, reruns cancelled
jobs, updates the plugin (whose first try fails on a clone timeout every time:
S64), and runs `setup.sh` once no run is active. A run also shipped while CI
was red (S59). This is CDT-777 criterion 7.

Scope-time readings (2026-12-22):

- The release commit `0e805a21` (`fix: v2.10.19 — Root-proof ack-record failure
  fixtures so the UID-0 CI control-plane job cannot write through them
  (CDT-893)`, tag `v2.10.19`) is `origin/master` and `$MROOT` `master`. Its CI
  run `51040176155` (attempt 2) is `completed` / `cancelled`: job `all-tests`
  (databaseId `157613164859`) was cancelled at step 3 ("Run bash
  tools/run-all-tests.sh --jobs 8"); the `control-plane` job is `success`. Job
  URL `https://github.com/cold-dark-void/claude-dev-team/actions/runs/51040176155/job/157613164859`
  answers HTTP 200.
- `gh` 2.108.0: `gh run list --commit <sha> --json headSha,status,conclusion,databaseId,attempt,url`;
  `gh run view <id> --json jobs` returns each job's `name`, `databaseId`,
  `conclusion`, `status`, and `steps[]`; `gh run rerun <run-id> --failed`
  reruns failed jobs; `gh run view <id>` / `--job <job-databaseId>` with
  `--log-failed` prints failed-step logs.
- `control-plane/chief/halts.go` `Watch` runs the scan passes on
  `DefaultWatchInterval` (5 s). `control-plane/chief/recovery.go` journals step
  rows as `repair` rows under target prefix `recovery:` through
  `AppendChecked` with idempotency keys; no new event kind is used.
- `control-plane/journal/replay.go` refuses any row after a run's terminal
  state except `side_effect slot.release`; `repair` has no state guard, so a
  dedicated episode run id accepts repair rows while a shipped ticket's
  completed run does not.
- `skills/control-plane/units.sh` `cp_build_stamp` stamps `main.version` from
  `<checkout>/control-plane/VERSION` and `main.commit` from
  `git -C <checkout> rev-parse --short HEAD`; `skills/control-plane/setup.sh`
  restarts `dev-team-chiefd.service` and polls `GET /v1/version` for the served
  commit.

## Design decision

- **Watch pass and episode identity.** `Chief.Watch` runs a post-release pass on
  its own bounded interval (seam for tests). Each poll resolves the newest
  release tag `vX.Y.Z` whose commit is on `origin/master` (remote-tracking
  `refs/remotes/origin/master` and the local `refs/tags/vX.Y.Z` peeled to that
  commit; CDT-906, no fetch refspec required), opens
  exactly one episode keyed by the full release commit SHA, and journals the
  episode. A newer release supersedes an older episode. Every step uses an
  idempotency key over release SHA, step, and run/job id, so ticks and chiefd
  restarts never repeat a journaled action or a page.
- **Durable record without a new event kind.** Every step is a `repair` row
  (closed kind set, `schema_version` unchanged) under a dedicated episode run
  id (`postrelease:<version>`), with observation JSON carrying the release
  version, full SHA, ticket names from the release subject, step, outcome, and
  detail. A question row carries the question text. Nothing is process memory:
  the restarted chiefd folds the episode from the journal. No new record file
  is created; the phone record stays row 15 (`notified.jsonl`), keyed by the
  episode run id and question row seq.
- **CI watch.** The pass reads runs for the release commit with `gh run list
  --commit <sha> --json headSha,status,conclusion,databaseId,attempt,url`, job
  detail with `gh run view <id> --json jobs`, and failed logs with `gh run
  view <id> --log-failed`. While any run is queued or in progress it waits. A
  cancelled or timed-out job gets at most one `gh run rerun <run-database-id>
  --failed` per run per release; a job cancelled again after that rerun is a
  failure. A failed job's test is classified against the release commit's
  changed paths (`git diff-tree --no-commit-id --name-only -r <sha>`): a test
  the diff touches, or a failure whose test/cause cannot be derived, blocks
  the deploy and opens a needs-operator question naming the failed job and its
  log link (`<run url>/job/<job databaseId>`); a failed test the diff does not
  touch is journaled on the episode for the release ticket and shown in the
  Chief UI without blocking. A `gh` error or empty run list is never read as
  green, and deploy requires positive all-success conclusions across every run
  on the release commit.
- **Hygiene.** The full changed-path list of the release commit is checked
  against the hygiene predicate (`\.db`, `.claude/runs`, `\.png`,
  case-insensitive); a match opens a needs-operator question naming the paths
  and blocks the deploy. Reading the full path list avoids the abbreviation
  `--stat` applies to long paths.
- **Plugin update.** Only after CI green and hygiene clean: `claude plugin
  marketplace update cold-dark-void`, then `CLAUDE_CODE_PLUGIN_GIT_TIMEOUT_MS=500000
  claude plugin update dev-team-edge@cold-dark-void`, then verify the installed
  version in `~/.claude/plugins/installed_plugins.json` equals the release
  version. Clone errors retry, at most 3 attempts total, each journaled; a
  non-clone error or a third failure opens a blocking question.
- **Chiefd deploy (the proven suspend-and-resume procedure).** With the release
  plugin version verified: wait for any active run in its own release step
  (between the version bump and the tag push) to finish its push; ensure the
  build checkout is at the release commit (a clean `master` that is an ancestor
  fast-forwards; otherwise a question and no `setup.sh`); suspend every active
  run; journal the deploy intent and spawn `setup.sh` detached (`timeout 900`)
  so the restart of `dev-team-chiefd.service` does not kill the deploy child;
  after the restart read `GET /v1/version` and require the release commit and
  plugin version; resume each run the leg suspended; then check each resumed
  run's `last_output_ts` moves within 3 minutes. One deploy attempt per
  episode; any failure, version mismatch, or stalled `last_output_ts` opens a
  needs-operator question, and every run the leg suspended is resumed before
  the question is served.
- **UI and cards.** The episode is served in the Chief UI (`/v1/runs` and the
  run detail) with its release version, ticket names, each step, and any open
  question (`needs_operator`, `operator_question`); the question pages once
  through the existing phone channel and clears when its condition clears or a
  newer release supersedes it. The UI word map covers every post-release step.
  Decision cards that record a driver-sent answer use actor
  `claude-opus-driver` and `decided_by: operator`; autopilot-passed gates stay
  `decided_by: auto`; no card uses `decided_by: user`.

Considered and rejected:

- **Waiting for no active run before deploying** — operator answer 1 and the
  proven procedure since 2026-12-21 (eight clean deploys): suspend every active
  run, deploy, resume every suspended run, and check `last_output_ts` moves
  within 3 minutes. A live upgrade with a run in mid-turn is unsafe (CDT-889).
- **A new journal event kind or schema bump** — the closed kind set (ADR 0001)
  already carries `repair` rows with observation/action and an idempotency key;
  a dedicated episode run id plus `repair` rows needs no migration.
- **Journals on the shipped ticket's run** — that run is terminal and replay
  refuses any row after terminal except `slot.release`; the dedicated episode
  run id leaves the ticket run's history untouched.
- **A Linear client or Linear comment** — chiefd keeps no Linear client (AC8;
  ADR 0001 narrow boundary); a foreign failed test is reported on the episode
  for the ticket and shown in the Chief UI.
- **A second automatic rerun of a cancelled job** — answer 3: one
  `gh run rerun <id> --failed`; a job cancelled again raises the question.
- **Blocking on a foreign failed test** — answer 3: reported on the ticket,
  non-blocking.
- **`git show --stat` for the hygiene read** — long paths are abbreviated; the
  full changed-path list is checked with the same predicate.
- **Changing `setup.sh` for automated use or editing the CI workflow** —
  operator answer 5: chiefd code and its tests only.

## MUST

- **M1 — Episode trigger and identity (AC1).** The watch MUST resolve the newest
  release tag on `origin/master`, open one episode per release commit SHA,
  supersede an older episode on a newer release, and make every step idempotent
  across ticks and restarts.
- **M2 — Positive green CI (AC2).** CI MUST be read with `gh` for the release
  commit; the pass MUST wait while any run is queued or in progress, MUST
  require all-success conclusions, and MUST NOT read a `gh` error or an empty
  run list as green.
- **M3 — One cancelled-job rerun (AC3).** A cancelled or timed-out job MUST get
  at most one `gh run rerun <run-database-id> --failed` per run per release; a
  job cancelled again after that rerun MUST be treated as a failure under M4.
- **M4 — Failure classification (AC4).** A failure whose test the release diff
  touches, or whose test/cause cannot be derived, MUST block the deploy and
  open a needs-operator question naming the job and its log link; a foreign
  failed test MUST be journaled on the episode for the release ticket and
  shown in the Chief UI without blocking.
- **M5 — Hygiene block (AC5).** The full changed-path list of the release
  commit MUST be checked for `.db`, `.claude/runs`, and `.png`; a match MUST
  open a needs-operator question naming the paths and block the deploy.
- **M6 — Plugin update and verification (AC6).** The plugin update MUST use the
  marketplace update and `CLAUDE_CODE_PLUGIN_GIT_TIMEOUT_MS=500000` update
  commands, MUST verify the installed version in
  `~/.claude/plugins/installed_plugins.json`, MUST retry clone errors at most 3
  attempts, and MUST open a blocking question on a non-clone error or third
  failure.
- **M7 — Self-deploy procedure (AC7).** After plugin verification, the deploy
  leg MUST wait for any run in its own release step, require the build checkout
  at the release commit, suspend every active run, run `setup.sh` detached with
  a journaled intent and one attempt per episode, require `/v1/version` to show
  the release commit and plugin version, resume every suspended run, and
  require each resumed run's `last_output_ts` to move within 3 minutes; any
  failure MUST raise a question and resume the runs it suspended.
- **M8 — Journal, UI, and no Linear client (AC8).** Every step MUST be
  journaled on the closed `repair` kind and served in the Chief UI with its
  step list and open question; an open question MUST serve `needs_operator`
  and its text, page once through the phone channel, and clear on condition
  clear or a newer release; the UI MUST word every post-release step; chiefd
  MUST keep no Linear client; no new event kind is added and `schema_version`
  is unchanged.
- **M9 — Post-deploy proof and ship scope (AC9, AC10).** The driver MUST verify
  one real release end to end after release; the ticket ships as one patch with
  `/release`; `skills/control-plane/setup.sh` manual-install behavior and
  `.github/workflows/smoke.yml` stay unchanged; no journal, `.db`, render, or
  shell-command-named file is committed; decision cards follow the actor and
  `decided_by` rules; foreign ship-gate failures are named and not fixed here.

## Acceptance criteria

### CDT-861

- **AC1.** When a release tag lands on `origin/master`, chiefd's watch
  resolves the newest release tag `vX.Y.Z` whose commit is on `origin/master`,
  opens exactly one post-release episode keyed by the release commit SHA, and
  journals the episode start. A newer release supersedes an older episode;
  ticks and chiefd restarts never repeat a journaled step or external action
  for the same episode. No Linear client call is made.
  Verify: bash control-plane/test.sh
- **AC2.** The watch reads CI for the release commit with
  `gh run list --commit <sha> --json headSha,status,conclusion,databaseId,attempt,url`
  and job detail with `gh run view <id> --json jobs`, waits while any run is
  queued or in progress, and proceeds only on positive all-success conclusions
  across every run on the release commit; a `gh` error or an empty run list is
  never read as green, and no deploy starts until CI is verified green.
  Verify: bash control-plane/test.sh
- **AC3.** When a job on the release commit is cancelled or timed out, chiefd
  issues at most one `gh run rerun <run-database-id> --failed` for that run and
  release, journaled once; the watch re-reads the run until the rerun
  concludes. A job cancelled again after that one rerun is treated as a failure
  under AC4.
  Verify: bash control-plane/test.sh
- **AC4.** A failed job on the release commit is classified against the
  release commit's changed paths (`git diff-tree --no-commit-id --name-only -r
  <sha>`): a failed test the diff touches, or a failure whose test or cause
  cannot be derived, blocks the deploy and opens a needs-operator question
  naming the failed job and its job log link (`<run url>/job/<job databaseId>`);
  a failed test the diff does not touch is journaled on the episode for the
  release ticket and shown in the Chief UI without blocking the deploy. A
  blocking question on the episode blocks the deploy until the failure clears
  or a newer release supersedes it.
  Verify: bash control-plane/test.sh
- **AC5.** The release hygiene check reads every path the release commit
  changes and requires none to match the hygiene predicate (`\.db`,
  `.claude/runs`, `\.png`, case-insensitive); any match opens a needs-operator
  question naming the offending paths and blocks the deploy.
  Verify: bash control-plane/test.sh
- **AC6.** With CI green and hygiene clean, chiefd updates the plugin with
  `claude plugin marketplace update cold-dark-void`, then
  `CLAUDE_CODE_PLUGIN_GIT_TIMEOUT_MS=500000 claude plugin update dev-team-edge@cold-dark-void`,
  and verifies the installed version in `~/.claude/plugins/installed_plugins.json`
  equals the release version. Clone errors retry, at most 3 attempts total,
  each journaled; a non-clone error or a third failure opens a needs-operator
  question and blocks the deploy.
  Verify: bash control-plane/test.sh
- **AC7.** With the release plugin version verified, chiefd deploys itself
  with the proven suspend-and-resume procedure: wait for any active run that is
  in its own release step (between the version bump and the tag push) to finish
  its push; require the build checkout at the release commit; suspend every
  active run; run `setup.sh` detached (`timeout 900`) with a journaled intent
  so the deploy survives chiefd's own restart; verify `/v1/version` reports the
  release commit and plugin version; resume each run the leg suspended; and
  check each resumed run's `last_output_ts` moves within 3 minutes. One deploy
  attempt runs per episode; a version mismatch, failed `setup.sh`, or a run
  whose `last_output_ts` does not move within 3 minutes opens a needs-operator
  question, and every run the leg suspended is resumed before the question is
  served.
  Verify: bash control-plane/test.sh
- **AC8.** Every post-release step and outcome is journaled on the episode
  using the closed `repair` kind (no new event kind, no `schema_version` bump)
  and served in the Chief UI with its release version, ticket names, each step,
  and any open question; the episode row carries `needs_operator: true` and the
  question text while a question is open, clears when the condition clears, a
  newer release supersedes it, or the operator stops the episode (CDT-920 AC6:
  `halted:operator_halt` serves no question and the watch skips the stopped
  episode); a deploy resume the record refused clears once the run is running
  or claimed, and a completed deploy never keeps a question open; the episode
  pages once through the existing phone channel; the UI words every
  post-release step and the closed-map test stays green; chiefd keeps no
  Linear client.
  Verify: bash control-plane/test.sh
- **AC9.** [process] (post-deploy) After this release, the driver verifies one
  real release end to end with no manual step: CI watched, a cancelled job
  rerun once, hygiene and plugin update complete, chiefd self-deploy with
  active runs suspended and resumed, `/v1/version` on the release commit, every
  step visible in the Chief UI, and any question paged to the operator. The
  driver verifies after release.
- **AC10.** [process] Shipped as one patch with `/release`;
  `.github/workflows/smoke.yml` and `skills/control-plane/setup.sh`
  manual-install behavior stay unchanged; no run journal, `.db` file, render,
  or shell-command-named file is committed; no new Linear projects or tickets
  are created; any decision card that records an answer the driver sent uses
  actor `claude-opus-driver` and `decided_by: operator`, autopilot-passed gates
  stay `decided_by: auto`, and no card uses `decided_by: user`; a ship-gate
  failure in tests this diff does not touch is named and not fixed here.

### CDT-906

- **AC1.** Tag lookup: `newestRelease` (`control-plane/chief/releasewatch.go`)
  resolves a release tag from the local tag namespace `refs/tags/vX.Y.Z`,
  peeled to its commit, and accepts it only when that commit equals the
  commit on `refs/remotes/origin/master` whose subject carries the version.
  No fetch refspec or git config is added or required (`remote.origin.fetch`
  stays `+refs/heads/*:refs/remotes/origin/*`), and every read stays offline
  (no `ls-remote`, `fetch`, `pull`, or `push`). A release pushed with default
  git config from a real clone of a bare origin — whose
  `refs/remotes/origin/tags/` namespace is empty — is therefore detected
  where the pre-fix code reports no release.
  Verify: bash control-plane/test-cdt906-releasewatch.sh
- **AC2.** Visible watch report: every `ScanReleaseWatch` pass records its
  last report in Chief — whether a release was found (version and SHA) or
  not, the reason (no version-bearing commit on `refs/remotes/origin/master`,
  no `refs/tags/vX.Y.Z`, tag commit not on `refs/remotes/origin/master`, or an
  unreadable git read), and the pass timestamp — including passes that return
  an error. `GET /v1/version` serves that report under `release_watch`, and
  the Chief UI renders it in plain words, so a watch that finds nothing is
  visible, not silent, and no watch-pass error is discarded unrecorded.
  Verify: bash control-plane/test-cdt906-releasewatch.sh
- **AC3.** Close-leg tag lookup: `originReleaseForTicket`
  (`control-plane/chief/finish.go`) uses the same local-tag lookup —
  `refs/tags/vX.Y.Z` peeled to a commit that equals the origin/master release
  commit SHA — instead of only checking that a remote-tracking tag ref exists.
  The shipped-close evidence names the local tag ref; a missing tag, or a tag
  pointing at a different commit than the origin/master commit naming the
  ticket, completes nothing.
  Verify: bash control-plane/test-cdt906-releasewatch.sh
- **AC4.** [process] (post-deploy) After this release, the driver verifies
  one real release end to end with no driver action: the pushed tag is
  detected within one watch interval under default git config with no fetch
  refspec added by hand, `postrelease:<version>` rows appear, CI is watched
  and a cancelled job is rerun, the plugin updates, chiefd self-deploys and
  answers `/v1/version` on the release commit, and the last watch report is
  visible in Chief and `/v1/version`. The driver verifies after release and
  does not halt on this AC.
- **AC5.** [process] Shipped as one patch with `/release`; the watch's
  CI/hygiene/plugin/deploy legs, the CI timeout,
  `.github/workflows/smoke.yml`, `skills/control-plane/setup.sh`, and the
  repo's git fetch config stay unchanged; no run journal, `.db` file, render,
  or shell-command-named file is committed; no new Linear projects or tickets
  are created; any decision card that records an answer the driver sent uses
  actor `claude-opus-driver` and `decided_by: operator`, autopilot-passed
  gates stay `decided_by: auto`, and no card uses `decided_by: user`; a
  ship-gate failure in tests this diff does not touch is named and not fixed
  here.

### CDT-908

- **AC1.** The `setup.sh` child the watch spawns finds every tool it needs
  under the chiefd unit's service PATH (on this node
  `/home/devteam/.grok/bin:/home/devteam/.local/bin:/usr/local/bin:/usr/bin`,
  which lacks `/usr/sbin` and `/home/devteam/bin`). Every external tool the
  deploy path invokes — the container build binary (`docker` on this node), `go`
  where the toolchain is resolved on the host, and the commands `setup.sh`
  already calls by name (`systemctl`, `curl`, `jq`, `sqlite3`, `timeout`,
  `bash`) — resolves to an executable from the child environment: either
  `setup.sh` resolves the toolchain explicitly or the watch supplies a
  login-equivalent PATH. `setup.sh` manual-install behavior and flags are
  unchanged. Tested with the unit's exact PATH, including a fixture where a
  required tool exists only in a login-only directory.
  Tool policy (TL round 1, CDT-908): the child's PATH is the service PATH plus
  the login dirs it lacks (`$HOME/bin`, `$HOME/.local/bin`, `$HOME/.grok/bin`,
  `/usr/local/sbin`, `/usr/sbin`, `/usr/local/bin`, `/usr/bin`, `/bin` — one
  policy, mirrored by `units.sh` `cp_extend_path` and pinned pair-for-pair). A
  tool with no fallback in the script blocks a missing lookup: `bash`, `docker`,
  `git`, `systemctl`, `timeout`. Each remaining AC1 name is resolved by a path
  the script carries, so the preflight names it in its row and blocks nothing:
  `curl` on wget, `jq` on the awk JSON reader, `sqlite3` on the plain file copy,
  and `go` because the build resolves its toolchain inside the pinned image
  (`units.sh` `cp_build` passes `go build` to `docker run … "$CP_IMAGE"`) —
  no host toolchain is on the deploy path.
  Verify: bash control-plane/test-cdt908-self-deploy.sh
- **AC2.** The deploy child's stdout and stderr go to
  `$MROOT/.claude/runs/chief/deploy/<version>.log` (the release version, for
  example `v2.10.26`); the watch records the log path and, once the child
  exits, its exit code on the episode's deploy row. A failed deploy (non-zero
  exit, `timeout` exit 124, or a `/v1/version` mismatch past the bound) opens a
  needs-operator question that names the log path and the last lines of that
  log. No child output is discarded.
  Verify: bash control-plane/test-cdt908-self-deploy.sh
- **AC3.** The deploy child runs outside `dev-team-chiefd.service`'s cgroup
  (`KillMode=control-group`) — for example in a transient user scope or unit
  created with `systemd-run --user` — so restarting chiefd inside the deploy
  does not signal the child and the build, install, and restart run to
  completion. A test with a throwaway user unit proves the child survives a
  restart of its parent unit.
  Verify: bash control-plane/test-cdt908-self-deploy.sh
- **AC4.** A deploy that cannot start fails fast: before spawning, the watch
  verifies the child can start (every required tool resolves under the child
  environment and the build checkout is ready at the release commit). A
  missing tool or wrong checkout raises its needs-operator question within
  60 s, spawns no `setup.sh`, and resumes every run the leg suspended before
  the question is served; it does not wait out the 900 s (`timeout 900`) bound.
  Verify: bash control-plane/test-cdt908-self-deploy.sh
- **AC5.** A deploy the watch did not spawn (for example the driver's own
  `setup.sh`) is not treated as the watch's deploy on the next boot: when the
  episode carries no spawn row and `/v1/version` already answers the release
  commit and plugin version, the watch journals the deploy as an external
  deployment and issues no suspend, no spawn, and no resume. It neither
  suspends nor resumes runs for that deploy.
  Verify: bash control-plane/test-cdt908-self-deploy.sh
- **AC6.** Every new deploy outcome (external/already-served, failed child
  with log path and exit code) is journaled on the closed `repair` kind for the
  episode with no new event kind and no `schema_version` bump, and is worded in
  the Chief UI word map; the closed-map test stays green.
  Verify: bash control-plane/test-cdt908-self-deploy.sh
- **AC7.** [process] (post-deploy) After this release, the driver verifies on
  the next release that chiefd deploys itself with no driver action:
  `setup.sh` started by the watch finds its tools, its output and exit code are
  recorded under `.claude/runs/chief/deploy/<version>.log`, the child survives
  the chiefd restart, `/v1/version` answers the release commit and plugin
  version, and every run the watch suspended is resumed and alive. The driver
  verifies after release.
- **AC8.** [process] Shipped as one patch with `/release`; scope is the
  release-watch deploy leg and what `setup.sh` needs to run without a login
  shell (`setup.sh` manual-install behavior and flags unchanged;
  `.github/workflows/smoke.yml` unchanged); tests use fakes and a throwaway
  user unit and never touch the live chiefd; no run journal, `.db` file,
  render, or shell-command-named file is committed; no new Linear projects or
  tickets are created; any decision card that records an answer the driver sent
  uses actor `claude-opus-driver` and `decided_by: operator`, autopilot-passed
  gates stay `decided_by: auto`, and no card uses `decided_by: user`; a
  ship-gate failure in tests this diff does not touch is named and not fixed
  here.

### CDT-914

- **AC1.** Supersede completes the episode: when a newer release supersedes a
  post-release episode (the `supersede/superseded` row lands on
  `postrelease:<version>`), the episode run reaches the journal state
  `completed` and `GET /v1/runs` serves it with `state: "completed"`; its
  `run_completed` result records `outcome: "superseded"`. The episode closes
  once: `supersedeOlderEpisodes` skips an episode already `completed`, so a
  later release writes no second `supersede` row and no row of any kind to a
  terminal episode.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC2.** Deploy completion terminates the episode: when the watch's deploy
  leg ends with nothing left to run — the record carries `clear/complete` and
  no open standing question — the episode run reaches `completed` with a
  `run_completed` result recording `outcome: "complete"` (never `superseded`).
  The transition is one atomic journal transaction over the existing closed
  lifecycle kinds (`run_claimed` → `run_started` → `run_completed`); no watch
  tick ever observes a post-release run in `claimed` or `running`, so no
  takeover, lease-lost, liveness, or idle-turn scan acts on it. An episode with
  an open standing question or without a clearing leg is not made terminal.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC3.** Startup repair: at chiefd startup a one-time repair moves every
  finished, non-terminal post-release episode to `completed`. Finished means
  the record carries `supersede/superseded`, or `clear/complete` with no open
  standing question (AC2); the completion
  result records `outcome: "superseded"` when a supersede row is present and
  `outcome: "complete"` when only `clear/complete` is. The repair appends
  through the journal engine (the normal journal path, never a direct database
  edit), is idempotent (a second boot writes no new rows), and leaves an
  in-progress episode (no supersede row and no clear/complete row) untouched.
  On a journal seeded with the live episodes, `GET /v1/runs` after the repair
  lists no `postrelease:*` run in state `new` except the newest one still
  watching and any episode with an open standing question.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC4.** No row after terminal, no watch regression: a watch pass over a
  terminal episode returns no error and journals no `repair` row. The
  `waiting_release` step is not journaled for a `completed` episode when the
  next release's run is in its release step, and the `ci`/`hygiene`/`plugin`/
  `deploy`/`clear`/`supersede` keys stay idempotent with no post-terminal row.
  On a non-terminal episode every watch leg (CI watch, rerun, classify,
  hygiene, plugin update, deploy, clear, question and page) behaves as before.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC5.** Closed kind set unchanged: no new event kind is added; the terminal
  transition uses only the existing journal kinds (`run_claimed`,
  `run_started`, `run_completed`), every watch step remains a `repair` row on
  `postrelease:<version>`, and `journal/schema.sql`'s `schema_version` and kind
  set are unchanged.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC6.** Chief labels every post-release run `release vX.Y.Z` from
  `release.version` in the run's key slot, never `ad hoc` or `probe`, on every
  surface that reads `runKey` (Runs list, board, timeline, palette, run detail
  crumb, phone list); a ticket-less non-release run still reads `ad hoc` and
  the probe run still reads `probe`.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC7.** Runs placement and Today/Needs-you exclusion: a post-release run is
  never placed in the Suspended band; a finished one is placed in the Done
  band (and outside the Active filter), the one still watching is placed in
  the Running band and in the Active filter, and the episode is labelled
  `release vX.Y.Z` in both. Every `postrelease:*` row is excluded from Today's
  lifecycle counts (`dayCounts`/`TODAY_COUNTS`: Shipped and day counts) and
  from Today's finished band, so repair-day completions never read as shipped
  work; a normal post-release watcher (no standing question, no failed deploy,
  no refused step it cannot retry) serves `needs_operator: false` and appears
  nowhere in Needs you. An episode that genuinely needs the operator keeps
  `needs_operator: true` on its existing state and appears in Needs you, with
  no synthetic `halted:*` journal state and no new event kind.
  Verify: bash control-plane/test-cdt914-release-terminal.sh
- **AC8.** [process] (post-deploy) After this release's deploy, the driver
  checks the live chiefd: `GET /v1/runs` lists no `postrelease:*` run in state
  `new` except the newest one still watching, the already-finished episodes
  read `completed`, the Chief UI shows each post-release row as
  `release vX.Y.Z` in Done (the watching one in Running) with none under
  Suspended, Today's Shipped/day counts and finished band exclude
  `postrelease:*` rows, and the normal post-release rows are absent from Needs
  you. The driver verifies after release and does not halt on this AC.
- **AC9.** Shipped as one patch with `/release`; no run journal, `.db` file,
  render, or shell-command-named file is committed; no new Linear projects or
  tickets are created; any decision card that records an answer the driver sent
  uses actor `claude-opus-driver` and `decided_by: operator`, autopilot-passed
  gates stay `decided_by: auto`, and no card uses `decided_by: user`; a
  ship-gate failure in tests this diff does not touch is named and not fixed
  here.

## Scope notes

- **Operator answers (binding, 2026-12-22):** (1) do not wait for idle —
  suspend every active run, run `setup.sh`, check `/v1/version`, resume each
  run, check each run's `last_output_ts` moves within 3 minutes; live upgrade
  with a run mid-turn is unsafe (CDT-889); (2) do not suspend a run in its own
  release step (version bump to tag push) — wait for its push first; (3) a
  cancelled job gets one `gh run rerun <id> --failed`; a foreign failed test is
  reported on the ticket and does not block; a touched failure blocks and
  raises a needs-operator halt; (4) plugin update retries clone errors at most
  3 tries; (5) scope is chiefd code and tests — no CI workflow change, no
  `setup.sh` manual-install change; (6) patch release with `/release`; (7)
  driver-correction cards actor `claude-opus-driver`, `decided_by: operator`,
  autopilot gates `auto`, never `user`; (8) never call `ask_user_question` and
  never Read a PNG — halt and state what is needed; (9) ship-gate failures in
  tests this diff does not touch are foreign — name them, do not fix here;
  (10) AC9 is post-deploy and verified by the driver after release; (11) never
  commit journals, `.db` files, renders, or files named after shell commands.
- **Episode run id and board fold.** A dedicated episode run id (for example
  `postrelease:<version>`) accepts `repair` rows after its episode opens; the
  shipped ticket's run is terminal and takes no `repair` row. The episode row
  is served as a post-release row and MUST NOT be folded away by the release
  ticket's attempt group (it is not an attempt of that ticket's run): the
  served `needs_operator` and question stay true off the episode's own row.
  Record ownership needs no new row: journal row 12 carries the state and row
  15 (`notified.jsonl`) carries the page record, keyed by the episode run id
  and the question row's seq.
- **Classification mapping.** A Go `--- FAIL: TestX` maps to the package
  directory parsed from the log's package path; a shell suite failure maps to
  the `test-*.sh` path. The failure counts as touched when the release diff
  changes that test file or any file in that package directory. A failure with
  no derivable test or cause (build, vet, lint, workflow, unparseable log, or a
  job cancelled again after its one rerun) fails closed and blocks.
- **Fail-closed keys.** A `gh` error or empty run list is never green; an
  underivable failure blocks; a cancelled job after its one rerun blocks; a
  third plugin update failure blocks; a `/v1/version` mismatch, failed
  `setup.sh`, or unmoved `last_output_ts` blocks with a question. The deploy
  leg resumes every run it suspended before serving the question.
- **`setup.sh` and checkout.** `setup.sh` keeps its manual-install behavior and
  flags unchanged; CDT-908 allows changing what `setup.sh` needs to run without
  a login shell (explicit tool resolution, or the child environment's PATH).
  Its build stamp reads `<checkout>/control-plane/VERSION` and `git -C
  <checkout> rev-parse --short HEAD`; the deploy leg therefore requires the
  checkout at the release commit before spawning it. The deploy child MUST
  outlive chiefd's unit restart: run it outside the unit's cgroup (a transient
  user scope or unit), redirect its stdout and stderr to
  `.claude/runs/chief/deploy/<version>.log`, record the log path and exit code
  for the episode row, and fold the outcome from the journal, the exit code,
  and `/v1/version` after restart, with journal intent written before spawn.
- **SPEC number collision.** `specs/core/` on this branch tops out at SPEC-061,
  so this ticket first took SPEC-062. The sibling worktree `feat/CDT-892` landed
  first with SPEC-062 (`SPEC-062-chiefd-read-model-and-journal-coalescing.md`),
  so this spec — the branch that lands second — renumbers to SPEC-063 at the
  `origin/master` merge (TDD Version History precedent, e.g. SPEC-057 from
  SPEC-056 at the CDT-855 seal).
- **Out of scope.** No CI workflow change, no `setup.sh` manual-install
  behavior or flag change (CDT-908 tool resolution / child env is in scope), no
  Linear client, no new Linear projects or tickets, no new record path, no
  journal event kind or schema bump, no automatic fix or retry of foreign test
  failures.
- **CDT-906 tag namespace and visible report.** On this node's default git
  config a release push writes `refs/tags/vX.Y.Z` and
  `refs/remotes/origin/master`, never `refs/remotes/origin/tags/vX.Y.Z`; both
  `newestRelease` (releasewatch.go) and `originReleaseForTicket` (finish.go)
  read the local tag peeled to its commit and require it to equal the
  origin/master commit (CDT-906 operator answer: no fetch refspec change). The
  watch's last report — release found or not, and why — is held in Chief,
  served by `GET /v1/version` under `release_watch`, and rendered in the Chief
  UI, so a watch that finds nothing is visible. The watch's CI/hygiene/plugin/
  deploy legs, the CI timeout, `.github/workflows/smoke.yml`, and `setup.sh`
  manual-install behavior are unchanged.
- **Operator answers (binding, 2026-12-23, CDT-908):** (1) scope is the
  release-watch deploy leg (`control-plane/chief/releasewatch.go`,
  `control-plane/chief/seams.go`) and what `setup.sh` needs to run without a
  login shell — no other product changes; (2) patch release with `/release`;
  (3) a card recording an answer the driver sent uses actor
  `claude-opus-driver` and `decided_by: operator`, autopilot-passed gates stay
  `decided_by: auto`, never `user`; (4) never call `ask_user_question` and never
  Read a PNG — halt and state what is needed; (5) ship-gate failures in tests
  this diff does not touch are foreign — name them, do not fix here; (6) never
  commit journals, `.db` files, renders, or files named after shell commands;
  (7) do not run `setup.sh` against the live chiefd from inside the run — test
  the deploy leg with fakes and a throwaway user unit.
- **CDT-908 service PATH, cgroup, log, and external deploy.** Observed at scope
  time on this node: the unit environment is
  `PATH=/home/devteam/.grok/bin:/home/devteam/.local/bin:/usr/local/bin:/usr/bin`
  and `KillMode=control-group`; `go` is `/usr/sbin/go`, `docker` is
  `/home/devteam/bin/docker`, and the interactive shell's `.bashrc` adds
  `/home/devteam/bin` and `/usr/sbin` — both absent from the service PATH.
  `spawnDetached` sets `cmd.Stdout, cmd.Stderr = nil, nil` and `Setsid` leaves
  the child in the unit's cgroup. The escape is a transient user scope/unit
  (`systemd-run --user`; systemd 262 on this node), the child logs to
  `.claude/runs/chief/deploy/<version>.log` and records its exit code, a deploy
  that cannot start fails within 60 s (not at the 900 s bound), and a release
  identity already served with no spawn row in the episode is an external
  deploy: the watch journals it and suspends/resumes nothing.
- **CDT-914 terminal state, labeling, and repair (scope readings, 2026-12-24).**
  - Live evidence at scope time: `GET /v1/runs` serves nine `postrelease:` rows
    (`v2.10.25`–`v2.10.33`), all `state: "new"`, `ticket: ""`, `host: ""`, each
    with `release.version`; eight carry `supersede/superseded` (`v2.10.25`–`v2.10.32`;
    up to eight supersede rows each) and `v2.10.33` carries `clear/complete`
    after its deploy. Every journal row for an episode is a `repair` row; no
    lifecycle row exists for an episode run, so replay derives `new`.
  - Finished predicate: a post-release episode is finished when its record
    carries `supersede/superseded`, or `clear/complete` with no open standing
    question (AC2–AC3) — the record's only
    "nothing left to run" word; the ticket's "last step `deploy` ok" is read as
    `clear/complete` (the external/served-identity arm also journals
    `version_check/ok`, and clear follows once CI, hygiene, and plugin also
    answer). No other episode shape is repaired.
  - Terminal transition: the episode stays `new` while its watch is active. A
    `running` episode with no runner PID would be halted `lease_lost` by
    `ScanRunners`, and a `claimed`/`running` episode with no lease row would be
    selected by `TakeoverScan`; the close therefore journals `run_claimed` →
    `run_started` → `run_completed` in one transaction through `AppendChecked`,
    with `run_completed.result.outcome` = `superseded` (supersede) or `complete`
    (deploy clear). No new event kind; `schema_version` stays 3.
  - Post-terminal rows: journal replay refuses any row after a run's terminal
    row except `side_effect slot.release`, so the watch writes none: a completed
    episode skips `waiting_release` when the next release's run is in its
    release step, and `supersedeOlderEpisodes` skips a terminal episode (one
    supersede row per episode; the CDT-861 test that counted one row per later
    passing release is updated to the one-row rule).
  - Boot repair: chiefd's startup runs the same close for every finished,
    non-terminal `postrelease:` episode, before the watch loop serves; it is
    idempotent (terminal episodes are skipped; a second boot writes nothing)
    and uses the journal engine, never a direct database edit.
  - Chief UI (DRIVER-RULING-914-SCOPE-1): post-release runs are system
    watchers, not operator work. `runKey` returns `release vX.Y.Z` from
    `release.version` before the probe/ad-hoc words; `runStateKey` maps an
    active post-release row to `running` (Running band, Active filter, icon,
    and screen words follow the page's existing Running table), a completed one
    stays `completed` (Done, outside the Active filter), and a genuinely
    needs-operator episode keeps the served `needs_operator: true` reading on
    its existing state (Needs you); the Suspended band's `new`/`waiting`/
    `queued` keys never claim a post-release row. Every `postrelease:*` row is
    excluded from Today's lifecycle counts (`dayCounts`/`TODAY_COUNTS`: Shipped
    and day counts) and from Today's finished band, so the repair-day
    completions never read as shipped work, and a normal post-release watcher
    (no standing question, no failed deploy, no refused step it cannot retry)
    serves `needs_operator: false` and appears nowhere in Needs you. No
    synthetic `halted:*` journal state and no new event kind.

## Test

- `bash control-plane/test.sh` — the full control-plane suite, including new
  `control-plane/chief/cdt861_*_test.go` pins (injected seams: git refs, `gh`
  run list/jobs/rerun, `claude` plugin CLI and `installed_plugins.json`,
  `setup.sh` restart and `/v1/version`, suspend/resume and injected clock for
  `last_output_ts`) and the `control-plane/cmd/chiefd/web_test.go` post-release
  word-map pins with the closed-map check green.
- Red/green: on the pre-fix tree the episode pass, rerun, classification,
  hygiene, plugin update, deploy leg, and UI words are absent; the new pins
  fail and pass on the branch.
- `bash control-plane/test-cdt908-self-deploy.sh` — CDT-908 lane: Go pins for
  child tool resolution under the unit's exact PATH (including a tool present
  only in a login-only directory), deploy log path and exit code, the
  failed-deploy question naming the log tail, fast-fail within 60 s with the
  suspended runs resumed, external-deploy detection (no suspend/resume), and
  the closed-kind/UI word pins; plus a throwaway user-unit proof
  (`systemd-run --user`) that the deploy child survives a restart of a parent
  unit with `KillMode=control-group`.
- CDT-908 red/green: on the pre-fix tree `setup.sh` dies with `command not
  found` under the service PATH, `spawnDetached` discards output and stays in
  the unit cgroup, a failed deploy waits the 900 s bound, and an external
  deploy suspends and resumes runs; the new pins fail on the pre-fix tree and
  pass on the branch.
- `bash control-plane/test-cdt914-release-terminal.sh` — CDT-914 lane: Go pins
  for AC1 (supersede closes the episode `completed` with `outcome: "superseded"`;
  one supersede row per episode), AC2 (deploy clear closes it `completed` with
  `outcome: "complete"` in one transaction; no claimed/running intermediate
  observed), AC3 (boot repair over seeded finished episodes; idempotent second
  boot; in-progress episode untouched; `GET /v1/runs` has no `new` episode but
  the newest still watching and any open-question episode), AC4 (terminal episode gets no `waiting_release` or
  other repair row; watch pass returns no error), AC5 (closed kind set and
  `schema_version` unchanged), and the `cmd/chiefd` pins for AC6–AC7
  (`runKey` = `release vX.Y.Z`; active Running, completed Done, never Suspended;
  Today's lifecycle counts and finished band exclude `postrelease:*` rows; a
  normal watcher serves `needs_operator: false` and is absent from Needs you; a
  genuinely needs-operator episode keeps `needs_operator: true`). The staged
  conformance fixture row (`conformance/fixture.json` `postrelease:v2.10.20` and
  `conformance/fixture-view.js`'s release fold) and
  `TestTheStagedReleaseFoldMirrorsTheGoReleaseFold` pin the Go/JS copy waiver
  recorded in the plan's `## Copy-extract`.
- CDT-914 red/green: on the pre-fix tree the terminal transition, boot repair,
  `release vX.Y.Z` key, and Running/Done placement are absent; the new pins
  fail and pass on the branch.

## Validation

- Scope-time evidence (2026-12-22): `gh` 2.108.0 `--help` confirms `gh run list
  --commit`, `gh run view --json jobs` / `--log-failed`, and `gh run rerun
  --failed`; live run `51040176155` on release commit `0e805a21` (attempt 2)
  shows `all-tests` cancelled at step 3 (databaseId `157613164859`); job URL
  `https://github.com/cold-dark-void/claude-dev-team/actions/runs/51040176155/job/157613164859`
  returned HTTP 200; `$MROOT` `master` = `origin/master` = `0e805a21` = tag
  `v2.10.19`.
- Scope-time code reading: `control-plane/chief/halts.go` `Watch` (5 s
  `DefaultWatchInterval`); `control-plane/chief/recovery.go` repair-row family
  and `AppendChecked` keys; `control-plane/journal/replay.go` `applyRepair` and
  the terminal-state gate (`closesTheSlotLedger` admits only `slot.release`
  past terminal); `control-plane/chief/board.go` `liveWorkNeeds` and
  `foldLiveWork`; `skills/control-plane/units.sh` `cp_build_stamp`;
  `skills/control-plane/setup.sh` restart and `/v1/version` poll;
  `control-plane/cmd/chiefd/web/app.js` `TIMELINE_RECOVERY_WORDS` and
  `JOURNAL_EVENT_WORDS`.
- Scope-time evidence (2026-12-23, CDT-908): the live unit
  `dev-team-chiefd.service` reports
  `Environment=DEVTEAM_MROOT=... PATH=/home/devteam/.grok/bin:/home/devteam/.local/bin:/usr/local/bin:/usr/bin`
  and `KillMode=control-group`; `go` resolves from `/usr/sbin/go` (and
  `/usr/bin/go`), `docker` lives in `/home/devteam/bin/docker`, and the
  interactive shell's `~/.bashrc` adds `/home/devteam/bin` and `/usr/sbin` to
  PATH — neither directory is in the unit PATH. The v2.10.26 journal
  (`postrelease:v2.10.26`) shows `deploy` `spawned` at 12:07:54Z, then
  `waiting_version` until the 12:23:14Z bound, with no setup child output, exit
  code, or log path recorded.
- Scope-time evidence (2026-12-24, CDT-914): live `GET /v1/runs` (chiefd on
  `127.0.0.1:8090`) serves nine `postrelease:` rows (`v2.10.25`–`v2.10.33`),
  all `state: "new"`, `ticket: ""`, `host: ""`, each with `release.version`;
  `postrelease:v2.10.25`–`v2.10.32` carry `supersede/superseded` (up to eight
  rows each, one per later release) and `v2.10.33` carries `clear/complete` at
  seq 566711. The live journal (`$MROOT/.claude/runs/run.db`) holds only
  `repair` rows for every episode run id (no `run_claimed`/`run_started`/
  `run_completed`). `journal/replay.go` `applyCompleted` requires
  `StatusRunning` and refuses any row after `Terminal` except `side_effect`
  `slot.release`; `chief/ladders.go` `ScanRunners` halts a `running` run whose
  recorded runner PID is dead, and `chief/takeover.go` `takeoverSelect` selects
  `claimed`/`running` runs with no lease row. v2.10.31 seq 564799 and v2.10.32
  seq 566050 show `waiting_release` rows journaled after `clear/complete`.
- Implementation-time validation: pending on `feat/CDT-914` (record red/green
  results and the full suite run when the branch lands).

## Version History

| Date | Change |
|------|--------|
| 2026-12-24 | CDT-914: scoped (light) — post-release episodes reach `completed` on supersede (`outcome: "superseded"`) or deploy clear (`outcome: "complete"`) through one `run_claimed`→`run_started`→`run_completed` transaction (no new kind, `schema_version` 3); a boot repair completes the installed finished episodes idempotently and skips the in-progress newest; terminal episodes take no later `waiting_release`/`supersede` row (one supersede row per episode); Chief labels episodes `release vX.Y.Z`, routes them out of Suspended (active Running, completed Done), excludes every `postrelease:*` row from Today's lifecycle counts/finished band and from Needs you, and keeps `needs_operator: true` only on an episode that genuinely needs the operator (no synthetic `halted:*`, no new kind) — DRIVER-RULING-914-SCOPE-1. New `### CDT-914` AC1–AC9; AC8 is `[process]`. |
| 2026-12-23 | CDT-908: scoped (light) — the watch's deploy leg spawns `setup.sh` in a transient user scope/unit outside `dev-team-chiefd.service`'s cgroup, with stdout/stderr to `.claude/runs/chief/deploy/<version>.log`, exit code and log path recorded, and the failed-deploy question naming the log tail; the child resolves every tool under the unit's PATH (or the watch supplies a login-equivalent PATH); a deploy that cannot start fails within 60 s and resumes its runs; a deploy the watch did not spawn is journaled as external and suspends/resumes nothing. New `### CDT-908` AC1–AC8; AC7 and AC8 are `[process]`. |
| 2026-12-22 | CDT-906: scoped (light) — tag lookup reads the local `refs/tags/vX.Y.Z` peeled to a commit equal to the `refs/remotes/origin/master` release commit (no fetch refspec; both `newestRelease` and finish.go's close leg), the watch's last report is recorded in Chief and served by `GET /v1/version` (`release_watch`) and the Chief UI, and AC4 is post-deploy. New `### CDT-906` AC1–AC5; AC4 and AC5 are `[process]`. |
| 2026-12-22 | CDT-861: renumbered SPEC-062 → SPEC-063 on the merge of `origin/master` (v2.10.22, `2eb2b592`) — master owns SPEC-062 (Chiefd Read Model and Journal Coalescing, CDT-892); the Scope note's collision entry records the resolution. |
| 2026-12-22 | CDT-861: scoped — ACs confirmed and rewritten from the filed ticket plus the 11 binding operator answers; CI rerun and touched/foreign classification split into AC3/AC4; the suspend-and-resume self-deploy procedure (with the own-release-step wait and post-restart `/v1/version` check) is AC7; post-deploy driver proof is AC9 and ship scope/card rules are AC10; `repair` rows on a dedicated episode run id, full changed-path hygiene, and fail-closed readings recorded in Scope notes; SPEC-062 collision with `feat/CDT-892` noted. |
