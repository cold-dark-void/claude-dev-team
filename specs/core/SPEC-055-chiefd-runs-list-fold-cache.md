# SPEC-055: Chiefd Runs-List Fold Cache — List Reads Refold Only Changed Runs

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-17

**Covers**: `control-plane/chief/detail.go` (`detailOf`), `control-plane/chief/boardcache.go`
(`refreshBoard`, `boardRuns`, `boardSnapshot`), `control-plane/chief/chief.go` (`Runs`, `Halts`,
`haltRows`, `backfillTitle`, `runsFull`, `statusFull`), `control-plane/chief/halts.go` (`Watch`,
`ScanHalts`), `control-plane/chief/board.go` (`currentPhase`, `foldLiveWork`),
`control-plane/queue/queue.go` (`Slots`), `control-plane/journal/engine.go`,
`control-plane/chief/readcost_test.go` (new), `control-plane/test-perf-runs-list.sh` (new),
`control-plane/test-read-count-gate.sh` (new), `control-plane/cmd/chiefd/web_test.go`,
`control-plane/cmd/chiefd/web/app.js`

---

## Overview

On 2026-12-16 01:45Z, `GET /v1/runs` on chiefd 0.9.33 (`57ac130b`, 92-run journal,
212,033 events, 32 MB `run.db` plus a 4 MB WAL) took 10.6–21.5 s; `/v1/halts` took 8.8 s while
`/v1/runs/CDT-840` took 0.50 s and `/` 0.0007 s. chiefd burned about 150% CPU (57,300
CPU-seconds in 11 h 21 min) and started no child processes during a list request — the cost is
inside chiefd, not git. CDT-822 brought the same read to 0.2 s on 2026-12-13 with a derived
board cache; the list path has since regressed: `detailOf` falls back to `c.eng.Events(ctx,
runID)` + `detailFold` when `boardSnapshot` misses, `boardRuns` calls `Queue.Slots(ctx)` (which
reads `AllEvents` every call), and `/v1/halts` (`haltRows`) calls `c.eng.RunState(ctx, id)` per
run — a full decode/replay of every run's journal on every request.

The fix keeps the CDT-822 AC7 cache contract (no answer moves; freshness bound one poll) and
makes every list request read only the journal rows appended since the last fold. The root
cause is named from a CPU profile first (ruling 3), not guessed.

## Design decision

**The list read path refolds only runs whose rows changed since the last fold; a warm list
request decodes no unchanged run's history.**

- `/v1/runs` (`Runs` → `details`) and `/v1/halts` (`haltRows`) serve from the board cache's
  per-run replayed state and detail fold; `Queue.Slots` reads the queue's slot fold without a
  full-journal `AllEvents` decode per request.
- `detailOf` never re-decodes a run whose `boardSnapshot` entry is current; `backfillTitle`
  and `currentPhase` read cached fold state and memoized store/ledger reads, not events.
- Proof is read-count based (AC4), not time based: the test counts journal reads through a
  read-count seam and fails when a warm list request reads an unchanged run's rows.
- AC1–AC3 are measured on a generated journal of the incident shape (92 runs, ~212,000 events,
  three runs of 15,000–23,000 events, `run_progress`-heavy, 4 active runs) in a harness with
  its own `DEVTEAM_MROOT` and loopback port — never the live MROOT, never :8090 (S49).

Considered and rejected:

- **Add a `/debug/pprof` route to chiefd** — out of scope (ruling 3); the profile runs in a Go
  profiling test or the read-only harness over a generated/copied journal.
- **Time-only assertions for AC4** — flaky in CI; AC4 counts journal reads (ruling 2), time
  checks use generous CI-stable bounds.
- **Replay-only cache with no read-count gate** — the regression was a silent fallback to full
  reads; only a read-count test catches the next miss.

## Acceptance criteria

### CDT-846

- **AC1.** `GET /v1/runs` answers in 0.5 s or less on a generated journal of the incident shape —
  92 runs, about 212,000 events, at least three runs of 15,000–23,000 events, `run_progress`-heavy —
  with 4 active runs and 8 open `/v1/stream` clients, measured on a harness chiefd over that
  generated journal with its own `DEVTEAM_MROOT` and ephemeral loopback port (never the live
  MROOT or :8090). The committed Go test asserts the warm list read inside a generous CI-stable
  time bound; the 0.5 s target is verified post-deploy by the driver on the live chiefd. Proof:
  `TestRunsListServesTheGeneratedJournalInsideTheBound` (`control-plane/chief/readcost_test.go`),
  driven by `control-plane/test-perf-runs-list.sh`.  
  Verify: bash control-plane/test-perf-runs-list.sh
- **AC2.** `GET /v1/halts` answers in 0.5 s or less on the same generated journal under the same
  conditions (4 active runs, 8 open streams), and its answer equals the full halt fold. Proof:
  `TestHaltsServesTheGeneratedJournalInsideTheBound` (`control-plane/chief/readcost_test.go`).  
  Verify: bash control-plane/test-perf-runs-list.sh
- **AC3.** chiefd uses less than 20% of one core when no request is open and 4 runs write
  `run_progress` at the incident rate (~2.2 rows/s total), with 8 open streams, shown on the
  generated-journal harness with simulated progress writers inside a generous CI-stable bound.
  Proof: `TestIdleCPUWithFourProgressWritersStaysUnderTheBound`
  (`control-plane/chief/readcost_test.go`).  
  Verify: bash control-plane/test-perf-runs-list.sh
- **AC4.** A list request (`GET /v1/runs` or `GET /v1/halts`) fails a test if it reads the events
  of a run whose rows have not changed since the last fold. The test counts journal reads (rows
  decoded from the journal), not time: on a warm cache the only reads are the seq high-water
  check and the tail rows appended since the last fold; unchanged runs' history is never decoded.
  The count rides a journal read-count seam (e.g. a read hook on `journal.Engine`) so no
  wall-clock assertion is needed. Proof: `TestWarmListRequestsReadNoUnchangedRunRows`
  (`control-plane/chief/readcost_test.go`), driven by `control-plane/test-read-count-gate.sh`.  
  Verify: bash control-plane/test-read-count-gate.sh
- **AC5.** The board's first paint does not wait on a slow `/v1/runs`: the CDT-819 boot-paint
  rule holds — `paintBootPath()` paints the URL's view/run synchronously before the board read
  resolves, and the boot ordering test plus the deep-links conformance suite stay green. Proof:
  `TestThePageOpensOneJournalStream` (`control-plane/cmd/chiefd/web_test.go`) and the
  deep-links conformance suite.  
  Verify: bash control-plane/test.sh -run TestThePageOpensOneJournalStream
- **AC6.** The AC1–AC3 proofs run on a generated journal of the incident shape (92 runs,
  ~212,000 events, three runs of 15,000–23,000 events, `run_progress`-heavy, 4 active runs) in a
  harness with its own `DEVTEAM_MROOT` (temp or copied root) and its own ephemeral loopback
  port — never the live MROOT, never :8090 (S49) — and no journal, `.db`, CPU profile, or render
  is committed. `GET /v1/runs` and `/v1/halts` answers equal the full-read fold, and a
  halt, completion, or progress row appended after one read stands in the next (the CDT-822 AC7
  parity and freshness bound one serve). Proof: `control-plane/test-perf-runs-list.sh` builds
  the generated journal under `mktemp -d`, sets `DEVTEAM_MROOT`/`DEVTEAM_RUN_DB`, binds an
  ephemeral port, and runs `TestRunsListServesTheGeneratedJournalInsideTheBound`,
  `TestHaltsServesTheGeneratedJournalInsideTheBound`,
  `TestIdleCPUWithFourProgressWritersStaysUnderTheBound`, and `TestCachedListReadsMatchTheFullFold`
  (`control-plane/chief/readcost_test.go`).  
  Verify: bash control-plane/test-perf-runs-list.sh
- **AC7.** [process] Root cause is found with a CPU profile first (in a profiling test or the
  read-only harness over the generated journal — no `/debug/pprof` route added to the live API),
  and the ship summary names the hot path the profile showed. Ship as a patch release with
  `/release` (`control-plane/VERSION` and the plugin version triple move together): before
  `/release`, fetch and rebase on `origin/master` (CDT-834 lands there too), then re-run
  `control-plane/test.sh` and `skills/control-plane/test.sh`. Gate cards follow the driver
  answers: a driver correction records actor `claude-opus-driver`, decided_by `operator`; an
  autopilot gate stays `auto`; never `decided_by: user`. A gate halt stops and waits for a
  driver correction.

## Scope notes

- Filed ACs 1–5 are kept as AC1–AC5 (restated testably); AC6 binds operator ruling 1 (generated
  journal / harness isolation, never live MROOT or :8090); AC7 binds rulings 3, 6, 7, 9, and 10
  (profile-first, patch release, CDT-834 rebase, no agent-written operator cards, no committed
  journal/profile/render artifacts).
- No council re-run after a driver ruling unless the ruling asks for one (ruling 7).
- The generated-journal harness is a test fixture only: it never writes under the live
  `$MROOT/.claude/runs/` and never binds :8090.

## MUST

- A warm list read (`GET /v1/runs`, `GET /v1/halts`) MUST decode no journal row of
  a run whose rows have not changed since the last fold: the only reads a warm
  serve makes are the seq high-water check and the tail rows appended since the
  last fold. The one exception is a warm serve of a **running** untitled run
  whose title resolves: that serve decodes the run's history once inside
  `AppendChecked` while it appends the run's `ticket.title` row (the seam counts
  it), and from that serve on the run reads titled, so steady state is the seq
  check plus the tail only.
- Every derived fold (the board cache, the halts fold, the queue's slot ledger)
  MUST answer exactly what the whole-journal fold answers — the same rows, the
  same fields, the same order — and MUST roll forward through the journal
  cursor, never replace the replay's rules with a second reading.
- A derived fold MUST fail closed: a failed read, a failed replay, or a
  regressed `journal.MaxSeq` (a fresh journal under the same engine) MUST reset
  the cached state and answer from the full fold.
- A `ticket.title` backfill MUST append only from the running state. A checked
  append decodes the run's whole history to refuse a running-only side effect,
  so appending it to a terminal run costs an unchanged run's whole journal on
  every serve for a row that can never land.
- The journal engine MUST carry a read-count seam (`SetReadHook`, `ReadStat`)
  that counts every decoded row, per run, including the reads inside a
  transaction, so a proof counts rows and asserts no wall clock.
- The seq high-water check MUST ride the one `journal.MaxSeq` helper; no package
  re-writes the `SELECT COALESCE(MAX(seq), 0) FROM events` statement.
- Every proof harness MUST build its own record root under `mktemp -d`
  (honoring `$TMPDIR`), export `DEVTEAM_MROOT`/`DEVTEAM_RUN_DB` at it, and remove
  it on exit — never the live record root, never the live chiefd on :8090
  (S49). No journal, `.db`, CPU profile, or render is committed.

## Test

- `bash control-plane/test-read-count-gate.sh` — AC4's count proof:
  `TestWarmListRequestsReadNoUnchangedRunRows` and
  `TestWarmServeOfAnUntitledTerminalRunReadsNothing` (`control-plane/chief/readcost_test.go`)
  fail a warm serve that decodes an unchanged run's rows; the gate asserts the
  warm request's own log line reports 0 decoded rows.
- `bash control-plane/test-perf-runs-list.sh` — AC1/AC2/AC3/AC6 on a generated
  journal of the incident shape:
  `TestRunsListServesTheGeneratedJournalInsideTheBound`,
  `TestHaltsServesTheGeneratedJournalInsideTheBound` (every served halt field
  equals the full fold),
  `TestIdleCPUWithFourProgressWritersStaysUnderTheBound`,
  `TestCachedListReadsMatchTheFullFold` (parity plus the freshness bound of one
  serve on a progress-derived reading).
- `bash control-plane/test.sh -run 'TestSlotsServesTheRolledForwardLedger|TestAParkRollsTheSlotLedgerForward|TestAFailedRollForwardResetsTheSlotLedger|TestARegressedJournalSeqResetsTheSlotLedger'`
  — the slot ledger's tail-fold parity against the full fold, the park's release
  rolled forward, its reset on a failed roll-forward, and its reset on a
  regressed journal seq. (`control-plane/test.sh` cds into `control-plane/` and
  runs `go test ./...`, so the `-run` filter is the selector; a package path is
  relative to that directory.)
- `bash control-plane/test.sh` — the full control-plane suite exits 0 across
  every Go package, post-rebase on `origin/master`.

## Validation

- The AC4 gate fails on the pre-fix bytes: with the title append unguarded, a
  warm list read decoded 470 rows for two requests — the untitled terminal run's
  405 rows, read again every serve for a row the closed run refuses. The same
  gate reads 0 rows on the fixed path.
- The freshness proof is non-vacuous on a progress-derived reading: the
  generated runs are quiet past their 1 s no-progress bound on a clock 30 s
  ahead, so `needs_operator` stands before the appended `run_progress` row and
  clears in the very next serve. An assertion on `State` alone passes on both
  reads and proves nothing.
- The committed AC3 bound (0.25 of one core) is tighter than the 0.5 the first
  cut shipped with; the measured reading is 0.003, so the margin is CI noise
  while a journal replay per stream tick stays far above the bar.
- The harness isolation is structural: both suite drivers source
  `control-plane/suite-env.sh`, which builds the temp root, exports the record
  root and journal path, and removes the tree on exit; the suite skips with
  exit 77 when the go toolchain is absent.

## Version History

| Date | Change |
|------|--------|
| 2026-12-17 | CDT-846: renumbered from SPEC-054 at the CDT-834 rebase (master owns SPEC-054, Chief Run Suspend and Resume). Added the MUST/Test/Validation/Version-History sections; the read-count gate covers the untitled terminal run and the queue slot ledger; AC3's committed bound tightened to 0.25. |
| 2026-12-17 | CDT-846: scoped from the 2026-12-16 chiefd incident (92-run journal, 212k events, a 10.6–21.5 s `GET /v1/runs`); read-count proof ruled over a time proof; the profile-first ruling and the harness isolation ruling recorded. |
