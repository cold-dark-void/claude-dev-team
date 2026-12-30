# SPEC-074: Chiefd Output Timestamps — Incremental Update-File Reads, Indexed Correlation, and Latency Gate

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-30

**Covers**: `specs/core/SPEC-074-chief-output-timestamp-incremental.md` (new); `specs/TDD.md`; `control-plane/chief/output.go`, `control-plane/chief/output_index.go` (new), `control-plane/chief/stream.go`, `control-plane/chief/chief_test.go`, `control-plane/chief/output_test.go`, `control-plane/chief/cdt961_output_cost_test.go` (new); `control-plane/test-chief-output-perf.sh` (new); `.github/workflows/smoke.yml`

---

## Overview

v2.10.61 (CDT-904) added a "last output" timestamp to Grok transcript records
(`control-plane/chief/output.go`). `readGrokOutputUpdates` does
`os.ReadFile` on the whole Grok session `updates.jsonl` beside the transcript,
splits it into lines, and JSON-decodes every line on every request;
`grokOutputTimestamp` then scans all updates for every output record
(O(records × updates)). It runs on the request path for
`GET /v1/runs/{id}/output` and the `/output/stream` feed, for every live run,
every poll, in every open tab. Grok session files grow to hundreds of MB on
long runs (CDT-904-r3 ran for days), so each poll re-reads gigabytes.

On 2026-12-30 at 02:47Z chiefd served `GET /v1/runs` in 11.7 s, 13.9 s, and
22.4 s (0.05 s before v2.10.61) and `GET /v1/checks` in 4–5 s; the process used
about 60% CPU and read about 900 MB/s from disk (`rchar` grew 9 GB in 10 s)
with only six connections open and the same 5 s board poll as v2.10.60.

The fix keeps the CDT-904 feature (no revert): timestamps stay the host's own
recorded update times, computed incrementally from appended bytes only, with
one-pass indexed correlation. Scope is `control-plane/chief/` and the handlers
in `control-plane/cmd/chiefd/`; `web/` is owned by CDT-959 (page) and CDT-960
(e2e), which reuses this spec's latency budgets.

## Design decision

**No request handler reads a whole session updates file or transcript.**

- **Incremental per-file read with a bounded reset window.** Keep, per updates
  file, the byte offset read so far and the last-seen timestamp per correlation
  key. On each request read only the bytes appended since the offset (bounded
  read), parse only those lines, and update the index; the tail read stays
  bounded by `OutputByteCap`. When the file shrinks or is replaced (offset past
  size, inode or mtime change), reset at `max(0, size - OutputByteCap)` and skip
  a partial first line. For a file larger than the cap, this tail window is the
  index start — the bounded-read resolution of AC2's "from the file start"
  wording and the AC5 full-scan comparison for records outside that window.
  Updates before that window are not retained, so their CDT-904 stamps are
  accepted loss for that cold/reset index lifetime; later appends do not recover
  them. The >`OutputByteCap` parity proof pins that loss and requires tail
  records to match a full scan.
- **One-pass index, O(records + updates).** One pass over the newly read
  updates builds lookup maps: tool-call id → last `tool_call` timestamp and
  last completed `tool_call_update` timestamp, and exact chunk text → last
  `agent_thought_chunk`/`agent_message_chunk` timestamp. Each output record is
  one lookup; a repeated key keeps the last matching update, the existing
  rule.
- **Bounded retained state.** The per-file state keeps only the minimal
  correlation keys and their last `timestamp_us` — never decoded update structs
  or raw lines.
- **Shared budgets.** The p95 budgets live as exported constants in package
  `chief` (with one load-scaled bound helper) so the CI performance gate and
  CDT-960's e2e suite assert the same numbers.

Considered and rejected:

- **Revert CDT-904** — rejected by the operator: fix forward, keep the last
  output timestamps.
- **Take the timestamp from the transcript file mtime only** — rejected as the
  sole source: a transcript's mtime clocks the whole file, not the record; the
  recorded `updates.jsonl` timestamp stays the correlation source (the journal
  `run_progress` reading or mtime may only be a fallback, never an invented
  stamp).
- **Read the whole updates file but cache decoded results / rely on the page
  to poll less** — rejected: `web/` is out of scope (CDT-959) and the file grows
  for days; the read itself must be incremental.
- **Time-only assertion with no read counter** — rejected: the 500 MB read
  proof counts bytes read through a seam, so a silent return to whole-file
  reads fails deterministically.

## Acceptance criteria

### CDT-961

- **AC1.** Latency budgets on the incident shape: on a seeded fixture of this box's data shape — 151 runs, about 600,000 journal events, four live Grok runs each with a large fake `updates.jsonl` (at least 64 MiB) beside a fake transcript — with two simulated Chief tabs polling `/v1/runs` and `/v1/checks` every 5 s and the four live runs' `/v1/runs/{id}/output` every 2 s, `GET /v1/runs` p95 is under 100 ms and `GET /v1/checks` p95 is under 50 ms, measured over at least 20 requests per endpoint against an in-process `httptest` Chief rooted in a temp tree. The bound is load-scaled by one documented CI factor when `CI` is set so a loaded runner does not flake, and an over-budget reading fails the test. Proof: the timed `TestCdt961…` proofs and the `BenchmarkCdt961…` benchmark in `control-plane/chief/cdt961_output_cost_test.go`.  
  Verify: bash control-plane/test.sh -run TestCdt961
- **AC2.** Incremental timestamp reads, no whole-file read: no request handler on the `/v1/runs`, `/v1/checks`, `/v1/runs/{id}/output`, or `/v1/runs/{id}/output/stream` path reads a whole Grok `updates.jsonl` or transcript file; timestamps are computed incrementally from a per-file byte offset and last-seen timestamp, reading only appended bytes (or taken from the file's mtime or the journal's own `run_progress` rows). With a 500 MB fake `updates.jsonl` beside a fake transcript in a temp home (never the real Grok sessions), one `/v1/runs/{id}/output` request reads under 1 MB from the updates file — counted by a byte-count seam — and answers inside the output budget. When the file shrinks or is replaced the offset resets to `max(0, size - OutputByteCap)` and the index rebuilds from that bounded tail window, skipping a partial first line; the retained state keeps only the minimal correlation keys and their last timestamps.  
  Verify: bash control-plane/test.sh -run TestCdt961
- **AC3.** Indexed correlation, O(records + updates): the O(records × updates) scan is removed — one pass over the newly read updates builds lookup maps keyed by tool-call id (for `tool_call` and completed `tool_call_update`) and exact chunk text (`agent_thought_chunk`/`agent_message_chunk`), and each output record is one lookup; a repeated key keeps the last matching update exactly as before. A test over many records and many updates asserts each read update is visited at most once per pass (the visit count is not records × updates). Proof: `TestCdt961…` in `control-plane/chief/cdt961_output_cost_test.go`.  
  Verify: bash control-plane/test.sh -run TestCdt961
- **AC4.** Performance gate (release gate) runs in CI: the benchmark test seeds a large journal and large fake session files and asserts AC1's latency budgets; it runs in CI under `go test ./...` in `control-plane/test.sh` and the `control-plane` job in `.github/workflows/smoke.yml`, a regression past the budget fails the build (proved by a bound check that rejects an over-budget synthetic reading), and the test completes inside the CI job's 10-minute timeout. The budget constants and the load-scaled bound helper are exported from package `chief` so CDT-960's e2e suite imports and reuses the same budgets for the page's first data.  
  Verify: bash control-plane/test.sh -run TestCdt961
- **AC5.** Last-output text stays correct: the existing output timestamp tests still pass — `TestGrokOutputTailUsesRecordedUpdateTimestamp`, `TestGrokOutputStreamUsesRecordedUpdateTimestamp`, and `TestGrokOutputLinesWithoutRecordedUpdatesDoNotInventTimestamp` (`control-plane/chief/output_timestamp_test.go`) — the incremental path answers exactly what a full scan of the same updates file answers across appended writes and a session-boundary rewrite, the last matching update wins, timestamps keep the `2006-01-02T15:04:05.000Z` format, and no timestamp is invented when no update matches.  
  Verify: bash control-plane/test.sh -run TestGrokOutput
- **AC6.** [process] Live-box before/after readings at the release gate: on this box's data shape (151 runs, about 600,000 journal events, four live Grok runs with large session files) against a temp chiefd rooted in a temp tree with fake host files (never dev-team-chiefd or the real Grok sessions), the driver measures `/v1/runs` and `/v1/checks` p95 before (v2.10.61 baseline) and after the fix with two tabs open, and records both readings in the ship summary; the CI test budgets stay in AC1 and AC4.
- **AC7.** [process] Ship and gate cards: ship as a patch release with `/release` as soon as the suite and the performance gate are green, with no render review and no driver halt; the change stays in `control-plane/chief/` and the handlers under `control-plane/cmd/chiefd/` (plus this spec, `specs/TDD.md`, and control-plane test drivers), and `control-plane/cmd/chiefd/web/` and CDT-960's e2e suite are untouched; a decision card that records an answer the driver sent as a correction uses actor `claude-opus-driver` and decided_by `operator`, an autopilot gate stays decided_by `auto`, and no card ever writes decided_by `user`.

## MUST

- No request handler on the `/v1/runs`, `/v1/checks`, `/v1/runs/{id}/output`, or `/v1/runs/{id}/output/stream` path MUST read a whole Grok `updates.jsonl` or transcript file; the tail read MUST stay bounded by `OutputByteCap`.
- Grok output timestamp reads MUST be incremental — per-file byte offset and last-seen timestamp, appended bytes only — and MUST reset the offset and rebuild the index when the file shrinks or is replaced. For files larger than `OutputByteCap`, cold/reset indexing MUST start at `max(0, size - OutputByteCap)` rather than reading from byte zero; stamps whose matching updates precede that window are the documented accepted loss.
- Correlation MUST be one pass over the read updates, O(records + updates), with the last matching update winning; the O(records × updates) scan MUST be removed.
- Retained per-file state MUST keep only the minimal correlation keys and their last timestamps, never decoded update structs or raw lines.
- The latency budgets MUST be asserted by a test that seeds the incident shape and runs in CI; a regression past the budget MUST fail the build; the budgets and the load-scaled bound helper MUST be exported from package `chief` for CDT-960's e2e suite to reuse.
- Tests MUST use fake host files under a temp home and an in-process or temp chiefd — never dev-team-chiefd, the live record root, or the real Grok sessions, and never bind `:8090`.
- Changes MUST stay in `control-plane/chief/` and the handlers under `control-plane/cmd/chiefd/` (plus this spec, `specs/TDD.md`, and control-plane test drivers); `control-plane/cmd/chiefd/web/` and CDT-960's e2e suite MUST NOT change, and CDT-904's last-output feature MUST NOT be reverted.
- The ship MUST be one patch release via `/release` with no render review and no driver halt; decision cards MUST follow the actor rules (driver correction `claude-opus-driver`/`operator`, autopilot gate `auto`, never `user`).

## Test

- `bash control-plane/test.sh -run TestCdt961` — AC1–AC4 proofs in
  `control-plane/chief/cdt961_output_cost_test.go` (new): the seeded incident
  shape p95 latency test and `BenchmarkCdt961…`; the 500 MB fake `updates.jsonl`
  byte-count proof (under 1 MB read per request); the O(records + updates)
  visit-count proof; the bound-rejection proof; and the incremental/full-scan
  parity proof, including the >`OutputByteCap` cold/reset accepted-loss proof.
- `bash control-plane/test-chief-output-perf.sh` (new) — the standalone driver
  for the same proofs under a temp root (`control-plane/suite-env.sh`), the
  one command the ship gate admits for the performance gate.
- `bash control-plane/test.sh -run TestGrokOutput` — AC5: the existing
  `control-plane/chief/output_timestamp_test.go` tests stay green.
- `bash control-plane/test.sh` — the full control-plane suite exits 0 in CI
  (`go test ./...`).

## Validation

- Baseline: at v2.10.61 (`c6c56fe3`), `readGrokOutputUpdates` reads the whole
  `updates.jsonl` with `os.ReadFile` on every call, and `grokOutputTimestamp`
  scans all updates per output record; `RunOutput` calls
  `stampGrokOutputLines` on every Grok tail request and
  `stampGrokOutputFrames` on every Grok output stream batch.
- The 500 MB byte-count proof is non-vacuous: the pre-fix reader reads the
  whole file, so the seam reads the full 500 MB; the fixed reader reads only
  the appended bytes plus the bounded tail.
- The latency proof is load-scaled and CI-stable: p95 budgets are 100 ms for
  `/v1/runs` and 50 ms for `/v1/checks` with one documented CI factor, while
  the v2.10.61 regression produced 11.7–22.4 s on `/v1/runs` and 4–5 s on
  `/v1/checks` under the same poll shape.
- Isolation: the test fixtures live under `t.TempDir()` and the driver sources
  `control-plane/suite-env.sh`; no live root, real Grok session, or `:8090`
  binding is touched.

## Version History

| Date | Change |
|------|--------|
| 2026-12-30 | CDT-961: spec created — incremental Grok output timestamp reads, one-pass indexed correlation, exported latency budgets, and the CI performance gate for the v2.10.61 chiefd API regression. |
| 2026-12-30 | CDT-961: bounded cold/reset indexing to the final `OutputByteCap` bytes at `max(0, size - OutputByteCap)` and aligned AC2 with that bounded tail-window reset. |
