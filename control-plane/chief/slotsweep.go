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
// The rule is the run's replayed state: a named halt other than a parked one —
// halted:workflow_halt (SPEC-044 CDT-731 AC7, D8) and halted:operator_ask
// (SPEC-059 ### CDT-883 AC1) hold their slot for the operator — completed, or
// failed. A parked run holds its slot until the operator's close, and every
// other state is a live run that is entitled to its slot.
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
		if s.State != queue.SlotHeld || resupervised[s.RunID] {
			continue
		}
		st, err := c.eng.RunState(ctx, s.RunID)
		if err != nil {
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
	return out
}

// sweepReleasesState is AC2's rule as one decision over the replayed state: the
// release rides a state that has ended the run's work — a named halt the
// operator did not park, a terminal state, or SPEC-054's park (AC5: a suspended
// run holds no slot). The suspend fold closes the slot in its own transaction,
// so this leg only sweeps a slot an older chiefd left held on a parked run.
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
	return st.Status == journal.StatusHalted && !st.IsParked()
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
