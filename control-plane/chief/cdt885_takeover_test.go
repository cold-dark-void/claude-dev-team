package chief

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

type cdt885TakeoverAgent struct {
	*takeoverAgent
	mu        sync.Mutex
	completed map[string]bool
	named     map[string]bool
}

func (f *cdt885TakeoverAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		completed, named := cap.CompletedTurnIdle()
		f.mu.Lock()
		if f.completed == nil {
			f.completed = map[string]bool{}
			f.named = map[string]bool{}
		}
		f.completed[req.RunID] = completed
		f.named[req.RunID] = named
		f.mu.Unlock()
	}
	return f.takeoverAgent.Supervise(ctx, eng, req, sessionOut)
}

// MUST/CDT-885 AC4: a takeover resume of a session whose newest event is a
// completed turn seeds the same correction gate as the live capture.
func TestCDT885TakeoverResumeSeedsCompletedTurnIdle(t *testing.T) {
	const runID = "CDT-885-TAKEOVER-COMPLETE"
	eng := newEngine(t)
	f := cdt859FixSession(t, "sess-cdt885-takeover")
	f.turnEndedIdle(cdt859Stamp(0))
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, f.sid, true)

	ag := &cdt885TakeoverAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: ag},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 5 * time.Second
	c.baseCtx = context.WithValue(context.Background(), takeoverBaseKey, true)
	st := stateOfRun(t, eng, runID)
	cand, ok := takeoverSelect(st, run.Lease{}, false, takeoverClock(30*time.Second)())
	if !ok {
		t.Fatal("the seeded run is not takeover-eligible")
	}
	line := c.takeoverResume(context.Background(), cand, hostadapter.HostGrok, f.sid,
		TakeoverRun{RunID: runID, State: cand.State})
	if line.Outcome != TakeoverTaken {
		t.Fatalf("takeover outcome = %s (%s), want taken", line.Outcome, line.Reason)
	}
	ag.mu.Lock()
	completed, named := ag.completed[runID], ag.named[runID]
	ag.mu.Unlock()
	if !named || !completed {
		t.Fatalf("takeover capture completed-turn reading = (%v, %v), want (true, true)", completed, named)
	}
}
