package hostadapter

import (
	"context"
	"io"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// cdt874C3Adopter is a node agent carrying the shim reattach verb: it reads
// the reattached capture at AdoptSupervise entry — the point the adapter's
// seed must already show — and again after a tick with no premise pending and
// no frame arriving.
type cdt874C3Adopter struct {
	fakeAgent
	calls                 int
	hasCapture            bool
	entryIdle, entryNamed bool
	tickIdle, tickNamed   bool
}

func (a *cdt874C3Adopter) AdoptSupervise(_ context.Context, _ *journal.Engine,
	_ agent.StartRequest, sessionOut io.Writer) error {
	a.calls++
	cap, ok := sessionOut.(*Capture)
	if !ok {
		return nil
	}
	a.hasCapture = true
	a.entryIdle, a.entryNamed = cap.Idle()
	// Tick 1: no premise pending, no decoded frame, no write — the seeded
	// reading must stand unchanged.
	a.tickIdle, a.tickNamed = cap.Idle()
	return nil
}

// SPEC-058 AC2 (CDT-874-C3 Q2/Q3/Q4/Q9): Adapter.Adopt seeds the reattached
// capture from the shim-reported reading right after NoteInflight, before
// AdoptSupervise. True seeds idle, false seeds busy, and nil (the pre-C3 shim
// shape) leaves the capture's frame-derived (false,true) default. The seed
// survives tick 1 with no premise pending and no frame arriving, and fabricates
// no frame stamp (C1).
func TestCdt874C3AdoptSeedsTheReattachedCaptureIdleReading(t *testing.T) {
	captureLogTo(t)
	tr, fa := true, false
	cases := []struct {
		name              string
		idle              *bool
		wantIdle, wantNam bool
	}{
		{"shim reported idle", &tr, true, true},
		{"shim reported busy", &fa, false, true},
		{"shim reported unknown (nil)", nil, false, true},
	}
	for _, tc := range cases {
		ad := &cdt874C3Adopter{}
		a := &Adapter{Agent: ad}
		cap, err := a.Adopt(context.Background(), nil, AdoptRequest{
			RunID: "run-cdt874-c3", Host: HostGrok, InflightRequestID: 4, Idle: tc.idle})
		if err != nil {
			t.Fatalf("%s: adopt: %v", tc.name, err)
		}
		if ad.calls != 1 || !ad.hasCapture {
			t.Fatalf("%s: AdoptSupervise calls=%d capture=%v, want one *Capture",
				tc.name, ad.calls, ad.hasCapture)
		}
		if ad.entryIdle != tc.wantIdle || ad.entryNamed != tc.wantNam {
			t.Errorf("%s: capture idle at AdoptSupervise entry = (%v,%v), want (%v,%v)",
				tc.name, ad.entryIdle, ad.entryNamed, tc.wantIdle, tc.wantNam)
		}
		if ad.tickIdle != tc.wantIdle || ad.tickNamed != tc.wantNam {
			t.Errorf("%s: capture idle through tick 1 = (%v,%v), want (%v,%v)",
				tc.name, ad.tickIdle, ad.tickNamed, tc.wantIdle, tc.wantNam)
		}
		if idle, named := cap.Idle(); idle != tc.wantIdle || named != tc.wantNam {
			t.Errorf("%s: capture idle after Adopt = (%v,%v), want (%v,%v)",
				tc.name, idle, named, tc.wantIdle, tc.wantNam)
		}
		if got := cap.TurnEndTS(); got != "" {
			t.Errorf("%s: the seed stamped turn end %q, want \"\" (C1: seed names no stamp)",
				tc.name, got)
		}
		if got := cap.InflightRequestID(); got != 4 {
			t.Errorf("%s: inflight id = %d, want the shim's 4", tc.name, got)
		}
	}
}
