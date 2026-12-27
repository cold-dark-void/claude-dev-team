package chief

import (
	"context"
	"fmt"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
)

// slotSweepRelease is one slot the takeover scan's sweep gave back
// (SPEC-044 CDT-838 AC2): the run, the runner that held the slot, and the
// replayed state that named the release.
type slotSweepRelease struct {
	RunID  string
	Runner string
	// State is the run's replayed state at the pass — the cause the release row
	// carries (halted:<reason>, completed, failed).
	State string
}

// Line renders the sweep's report line on chiefd's stdout, which journald
// captures — the same channel the takeover report uses (SPEC-044 S1).
func (s slotSweepRelease) Line() string {
	return fmt.Sprintf("slot release: run %s runner %s — the run is %s",
		s.RunID, s.Runner, s.State)
}

// sweepSlots releases every held slot whose run has moved on (SPEC-044
// CDT-838 AC2). It runs on the takeover scan, so the first pass lands at
// startup and one follows every halt-watch tick.
//
// The rule is the run's replayed state: every named halt, including parked
// workflow and ask halts, plus completed, failed, and suspended runs releases
// a stale held slot. Live claimed and running runs keep their grant; runs
// resupervised in this pass are excluded by the caller.
//
// The sweep's act on a run is the release and nothing else:
//
//   - a run the same pass re-supervises is in resupervised and is left alone —
//     its held slot is the grant its re-admission re-derives;
//   - a run whose state the pass cannot read is left alone, never written;
//   - the release goes through the queue's release path, which re-reads the
//     run's state inside its own write transaction (queue.Queue.ReleaseSwept),
//     so a run the operator resumed between this pass's read and that write
//     keeps its slot;
//   - the release path is the one every other writer uses, so the slot ledger
//     and the caps fold read the same row.
//
// This is the backstop for a slot an older chiefd leaked on a run that will
// never supervise again; the write-path cure is the machine's own release
// (SPEC-044 CDT-838 AC1). A pass that releases nothing writes nothing.
func (c *Chief) sweepSlots(ctx context.Context, resupervised map[string]bool) []slotSweepRelease {
	if c.Queue == nil {
		return nil
	}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		// A slot ledger the scan cannot read stops the sweep, never the pass:
		// the takeover lines are the scan's report, and the next tick reads
		// the ledger again.
		return nil
	}
	var out []slotSweepRelease
	for _, s := range slots {
		// A stalled admission can leave a waiting row on a run that halted or
		// suspended behind it; the sweep closes both a held slot and an open
		// wait (CDT-920 AC5).
		if (s.State != queue.SlotHeld && s.State != queue.SlotWaiting) || resupervised[s.RunID] {
			continue
		}
		st, err := c.runState(ctx, s.RunID)
		if err != nil {
			// An unreadable held row keeps the CDT-920 sweep contract. A
			// waiting row is closed by the CDT-921 admission/recovery rule.
			if s.State == queue.SlotWaiting {
				released, rawErr := c.Queue.ReleaseSweptRaw(ctx, s.RunID, journal.ReasonJournalInconsistent)
				if rawErr == nil && released {
					out = append(out, slotSweepRelease{RunID: s.RunID, Runner: s.Runner,
						State: journal.ReasonJournalInconsistent})
				}
			}
			continue
		}
		if !sweepReleasesState(st) {
			continue
		}
		released, err := c.Queue.ReleaseSwept(ctx, s.RunID, st.Name(), sweepReleasesState)
		if err != nil || !released {
			continue
		}
		out = append(out, slotSweepRelease{RunID: s.RunID, Runner: s.Runner, State: st.Name()})
	}
	// A release or sweep is an admission tick: close stale waits and give a
	// freed slot to the oldest runnable waiter without waiting for another verb.
	_, _ = c.Queue.AdmitWaiting(ctx)
	return out
}

// sweepReleasesState is CDT-920 AC5's decision over the replayed state: every
// named halt, terminal state, and suspended run releases a stale held slot.
// The suspend and halt folds close slots in their own transactions; this leg
// sweeps slots an older chiefd left held.
func sweepReleasesState(st *journal.State) bool {
	if st == nil {
		return false
	}
	if st.IsTerminal() {
		return true
	}
	if st.IsSuspended() {
		return true
	}
	return st.Status == journal.StatusHalted
}

// logSlotSweep writes one line per slot the sweep released. A released slot
// never reappears in the ledger, so the line lands once per event and needs no
// dedupe.
func (c *Chief) logSlotSweep(releases []slotSweepRelease) {
	w := takeoverLog
	if w == nil {
		return
	}
	for _, r := range releases {
		fmt.Fprintln(w, r.Line())
	}
}
