package chief

import (
	"context"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The CDT-892 coalescing reading-parity proof (SPEC-062 ### CDT-892 AC3).
//
// The supervisor's rows are coalesced, so the journaled liveness stamp lags the
// in-memory reading by up to one cadence. Every reading — the board's quiet
// reading above all — judges the live stamp, so it fires at the instant it
// fired before the rows were coalesced. This proof pins that parity on an
// injected clock: the coalesced journal row plus the live overlay reads quiet
// at exactly the same instant as the per-tick journal row the coalescing
// replaced, and the coalesced row alone (no overlay) fires early — the drift the
// overlay exists to prevent.

func TestCDT892CoalescedRowsKeepTheQuietReadingInstant(t *testing.T) {
	eng := newEngine(t)
	ctx := context.Background()
	runID := "CDT-892-quiet"
	T0 := time.Now().UTC().Truncate(time.Second)
	const boundS = 10

	seedBoardEvent(t, eng, runID, journal.KindRunClaimed,
		journal.ClaimPayload{Owner: "node-agent-1", Token: 1, Ticket: runID,
			Workflow: "ticket", Model: "sonnet"})
	seedBoardEvent(t, eng, runID, journal.KindRunStarted,
		journal.StartPayload{StallLimitS: 3600, ProgressLimitS: boundS})
	seedBoardEvent(t, eng, runID, journal.KindHeartbeat,
		journal.HeartbeatPayload{Owner: "node-agent-1", Token: 1})
	seedBoardEvent(t, eng, runID, journal.KindRunProgress,
		journal.ProgressPayload{LastOutputTS: journal.FormatTS(T0)})

	st, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.ProgressLimitS != boundS {
		t.Fatalf("the seeded run carries ProgressLimitS %d, want %d", st.ProgressLimitS, boundS)
	}

	// The pre-fix shape: a journaled row at the true last-output T0 (a row every
	// tick kept the row at the reading).
	pre := quietReading(st, T0.Add(11*time.Second))
	if !pre {
		t.Fatal("the seeded run reads quiet 1s past its bound: the fixture is wrong")
	}

	// The coalesced shape: the last journaled row lags at T0−45s, the live stamp
	// holds the true T0. Overlaid, it fires at the same instant as the pre-fix row.
	stale := *st
	stale.ProgressTS = journal.FormatTS(T0.Add(-45 * time.Second))
	live := journal.FormatTS(T0)
	freshHB := journal.FormatTS(T0.Add(30 * time.Second))

	// Sweep the clock across the firing instant; the two shapes must agree.
	for step := -30; step <= 30; step += 5 {
		now := T0.Add(time.Duration(step) * time.Second)
		preFix := quietReading(st, now)
		postFix := quietReading(stale.WithLiveness(freshHB, live), now)
		if preFix != postFix {
			t.Errorf("quiet reading diverged at T0%+ds: pre-fix %v, coalesced+overlay %v — "+
				"SPEC-062 AC3: the reading fires at the same instant", step, preFix, postFix)
		}
	}

	// The firing instant is exactly T0+boundS for both shapes.
	if quietReading(st, T0.Add((boundS-1)*time.Second)) {
		t.Error("pre-fix reads quiet before its bound")
	}
	if quietReading(stale.WithLiveness(freshHB, live), T0.Add((boundS-1)*time.Second)) {
		t.Error("coalesced+overlay reads quiet before its bound: the overlay keeps the instant")
	}
	if !quietReading(st, T0.Add((boundS+1)*time.Second)) {
		t.Error("pre-fix does not read quiet past its bound")
	}
	if !quietReading(stale.WithLiveness(freshHB, live), T0.Add((boundS+1)*time.Second)) {
		t.Error("coalesced+overlay does not read quiet past its bound")
	}

	// Without the overlay the coalesced (stale) row fires ~45s early — the drift
	// the live overlay exists to prevent.
	if !quietReading(&stale, T0) {
		t.Error("the stale coalesced row alone does not fire early: the overlay is " +
			"what keeps the reading's instant, and the proof is vacuous")
	}
}
