package hostadapter

import (
	"context"
	"errors"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
)

// SPEC-044 ### CDT-859 AC3's wiring proof. `Adapter.CompleteFinished` takes the
// close through the optional FinishedCompleter seam, so the client `New` builds —
// the adapter chiefd actually runs on, and the one chief.New wires as its default
// close — must carry the verb: a client that does not is a chiefd where every
// finished close fails with ErrNoFinishedClose. The call has to reach
// `*agent.Agent` and answer the agent's own reading of the run.
func TestBuiltAdapterCarriesTheFinishedClose(t *testing.T) {
	eng := newEngine(t)

	if _, ok := any(NewClient(&agent.Agent{})).(FinishedCompleter); !ok {
		t.Fatal("NewClient's client carries no finished-run close verb: chiefd's " +
			"adapter refuses every finished close (SPEC-044 ### CDT-859 AC3)")
	}

	err := New(&agent.Agent{}).CompleteFinished(context.Background(), eng,
		"cdt859-wiring", agent.FinishedSignal{
			Signal: agent.SignalBanner, Matched: "the banner line"})
	if errors.Is(err, ErrNoFinishedClose) {
		t.Fatalf("the built adapter refuses the finished close: %v", err)
	}
	if err == nil {
		t.Fatal("the close of a run no journal knows answered no error")
	}
}

// The absence arm stays honest: a node agent with no close verb is the named
// refusal, so the reader records it and closes nothing.
func TestAdapterWithoutTheVerbRefusesTheFinishedClose(t *testing.T) {
	eng := newEngine(t)
	if _, ok := any(&fakeAgent{}).(FinishedCompleter); ok {
		t.Fatal("the test fake carries the close verb: the absence arm proves nothing")
	}
	ad := &Adapter{Agent: &fakeAgent{}, runs: map[string]*runRecord{}, seqs: map[string]int{}}
	err := ad.CompleteFinished(context.Background(), eng, "cdt859-wiring",
		agent.FinishedSignal{Signal: agent.SignalShipped, Matched: "the ship evidence"})
	if !errors.Is(err, ErrNoFinishedClose) {
		t.Fatalf("err = %v, want ErrNoFinishedClose", err)
	}
}
