# SPEC-052: Chiefd Shim Sweep — Journal-Scoped Ownership

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-15

**Covers**: `control-plane/chief/shim.go` (`sweepShims`, `shimSockets`, `ShimReport`),
`control-plane/chief/takeover.go` (`shimAdoptable`), `control-plane/shim/proto.go`
(`Spec`, `Reply`), `control-plane/shim/shim.go` (the serve loop's Status answer),
`control-plane/agent/shim.go` (`ShimRunner.Start`), `control-plane/agent/agent.go`
(the spawn site), `control-plane/journal/engine.go` (a path accessor),
`control-plane/chief/shim_test.go`, `control-plane/shim/shim_test.go`

---

## Overview

On 2026-12-15 at 18:28:12Z a harness chiefd started on 127.0.0.1:8337 for a
render (CDT-836). It used a copied journal
(`--db /tmp/CDT-836-renders/.../state/.claude/runs/run.db`) but set
`DEVTEAM_MROOT` to the real project root. At startup its shim sweep logged
`shim sweep: stopped the orphan shim of run CDT-834 (unknown to the journal)`.
Within one second the production run CDT-834 failed with
`run_failed reason=runner-exited:143`. The production chiefd (pid 328368,
journal `$MROOT/.claude/runs/run.db`) owned that run; its scope
`dev-team-shim-CDT-834-328368.scope` ended after 2h52m of work.

The cause is a root mismatch. `newShimSockets`
(control-plane/chief/shim.go) resolves the shim root as
`$MROOT/.claude/runs/shim` (`shim.StoreDir(root)`), not from the journal. Two
chiefd processes with the same `DEVTEAM_MROOT` and different journals share
one shim root. `sweepShims` stops every live shim whose run its own journal
does not know, and the takeover pass (`shimAdoptable`) probes the same shared
root. The scan repeats every tick, so one misplaced `DEVTEAM_MROOT` kills
every live run the foreign journal cannot name.

The fix keys every shim to the journal that spawned it. The shim carries an
ownership record in its spawn spec, reports it in Status, and the sweep and
the takeover pass read it before they act. A chiefd only sweeps, probes,
stops, or reattaches shims that belong to its own journal.

## Design decision

**The ownership record is the journal's absolute path, carried in the spawn
spec and echoed in Status.**

- `shim.Spec` gains `Owner string`. The agent sets it at the spawn site from
  the open journal (`journal.Engine.Path()`, a new accessor over the existing
  private `path` field). The spec already rides the shim's stdin pipe — the
  one channel that carries the run's environment (SPEC-044 AC7) — so the
  record adds no channel.
- The shim stores the owner with its config and answers it in the Status
  reply (`Reply.Owner`). The field is additive JSON: `ProtocolVersion` stays
  1, a pre-CDT-841 chiefd ignores the field, and a pre-CDT-841 shim answers
  none — that shim reads as ownerless and takes AC3.
- The chief resolves its own journal path once at construction
  (`Engine.Path()`), and every sweep stop and every takeover reattach gates
  on it.

Considered and rejected:

- **Journal-keyed shim root** — resolve the shim store from the journal
  directory instead of `$MROOT`. Structurally isolates two journals, but it
  moves every socket path: `SocketPathFits`, `MakeRunDir`, `RemoveRunDir`,
  the pidfile's recorded socket, and every live pre-upgrade shim go stale in
  one change. Heavier than the filed AC2 shape and riskier mid-flight.
- **Refuse `--db` outside `$MROOT`** — breaks the legitimate flows that ride
  a copied state root today (the conformance walker,
  `control-plane/cmd/chiefd/web/conformance/stream/live/walk.sh`, seeds a
  real chiefd over a `--db` outside `$MROOT`). The operator guidance (AC4)
  handles that case instead.

## Acceptance criteria

### CDT-841

- **AC1.** A chiefd whose journal is A never stops or reattaches a shim that
  another journal owns, even when both chiefds share one `DEVTEAM_MROOT` and
  one shim root. Red/green at the sweep seam: two chief values over two
  journals, one live shim each, one shared shim root; after the second
  chief's scan, the first chief's shim stands and stays attached, and the
  second chief's log names the skip, not a stop.
  `Verify: bash control-plane/test.sh ./control-plane/chief -run TestSweepShims`
- **AC2.** Every shim carries an ownership record: the absolute path of the
  journal that spawned it, set in the spawn spec at launch and reported in
  the Status reply. The sweep skips a shim owned by a foreign journal and
  logs it once per process:
  `shim sweep: skipped the shim of run X (owned by journal Y)`.
  `Verify: bash control-plane/test.sh ./control-plane/shim -run TestStatusReportsTheOwnerJournal ./control-plane/chief -run TestSweepShims`
- **AC3.** A shim with no owner record (a pre-CDT-841 shim) is never stopped
  by the sweep. Only the takeover pass of the same journal decides about it:
  a run its own journal selects may reattach to an ownerless shim as before.
  `Verify: bash control-plane/test.sh ./control-plane/chief -run TestSweepShims`
- **AC4.** The committed guidance states how to start a read-only chiefd over
  a copied state root safely: point `DEVTEAM_MROOT` at the copied root too,
  or run the render chiefd with `$DEVTEAM_CHIEF_SHIM=off` so it spawns and
  sweeps no shim. Home: `docs/internal/control-plane/copied-state-chiefd.md`
  (new), referenced from `docs/internal/control-plane/index.md`.
  `Verify: grep -c "DEVTEAM_MROOT" docs/internal/control-plane/copied-state-chiefd.md`
- **AC5.** The takeover reattach refuses a shim owned by another journal: the
  run takes the CDT-660 road, and the report says why.
  `Verify: bash control-plane/test.sh ./control-plane/chief -run TestTakeoverAdopts`
- **AC6.** The ownership record rides the socket protocol additively:
  `shim.ProtocolVersion` stays 1 after the change, and a Status reply without
  an owner is the AC3 ownerless shape.
  `Verify: bash control-plane/test.sh ./control-plane/shim -run TestUnknownProtocolVersionIsRefused`

## Scope notes

- The filed AC1 red/green names two real chiefd processes. Light-tier
  verification is seam-level (two chief values over one shared store); the
  two-process live variant rides the incident reproduction, not a committed
  CI test.
- A copied journal that also contains the foreign run's rows (the
  CDT-836-renders copy carries CDT-834) can still select that run in its own
  takeover. The lease-liveness row stays the guard against a double spawn;
  AC4's guidance is the operator mitigation. Deeper copied-journal scoping is
  out of scope here.
- The sweep reads a foreign shim's Status to learn its owner — the same read
  `Live()` already does — but never stops or reattaches from it.

## MUST

- The shim spawn spec MUST carry an ownership record: the absolute path of the
  journal that spawned the run (`Engine.Path()`), threaded to the shim runner
  and stamped into the shim's own spec at launch.
- A shim's Status reply MUST carry the ownership record back to the probing
  chiefd over the existing socket protocol (additive JSON fields; the protocol
  version MUST stay at 1).
- The shim sweep MUST stop a live shim only when the shim's ownership record
  names the sweeping chiefd's own journal; a shim whose record names a foreign
  journal MUST be skipped and named once per process
  (`shim sweep: skipped the shim of run X (owned by journal Y)`).
- A shim with no owner record MUST never be stopped by the sweep; only the
  takeover pass of its own journal decides about it.
- The takeover reattach MUST refuse a run whose shim is owned by another
  journal; the run MUST take the CDT-660 road and the report MUST name the
  foreign journal as the reason.

## Test

- `bash control-plane/test.sh ./control-plane/chief -run TestSweepShims` — the
  sweep seam: a foreign-owned shim is skipped and named; the own-journal and
  ownerless shapes stand.
- `bash control-plane/test.sh ./control-plane/shim -run TestStatusReportsTheOwnerJournal`
  — the Status reply carries the owner; an ownerless spec answers the empty
  owner shape.
- `bash control-plane/test.sh ./control-plane/chief -run TestTakeoverAdopts` —
  the takeover seam: a foreign-owned shim is refused with the reason; the
  own-journal reattach road is unchanged.
- `bash control-plane/test.sh` — the full control-plane suite exits 0 across
  every Go package (the release gate's own run is the receipt).

## Validation

- The new tests above fail on the pre-fix bytes: the sweep stopped every live
  shim it found in the shared root regardless of owner.
- The protocol stays wire-compatible: `shim/proto.go` keeps
  `ProtocolVersion = 1`; the owner fields are `omitempty` JSON on the spec and
  the reply, so a pre-upgrade shim that answers without an owner reads as the
  AC3 ownerless shape.
- The M14 ship-gate council audited all six ACs at `full` tier on
  2026-12-15 (AC1–AC6 verified or partially verified at 68–76, no refuted AC).

## Version History

| Date | Change |
|------|--------|
| 2026-12-15 | CDT-841: scoped — ACs confirmed and rewritten from the filed ticket; owner-record design recorded; the journal-keyed root and the `--db` refusal recorded as rejected. |
