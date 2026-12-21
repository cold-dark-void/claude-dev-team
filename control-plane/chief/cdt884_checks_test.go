package chief

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// seedPremiseNoTurn journals one closed premise pair carrying the CDT-884 reading:
// delivered false, the named cause, and the witness bound it passed.
func seedPremiseNoTurn(t *testing.T, eng *journal.Engine, runID, cause string, waitS int64) {
	t.Helper()
	ctx := context.Background()
	m, token := seedRunningAs(t, eng, runID, "node-agent-"+runID)
	seq, _, err := m.Intent(ctx, "node-agent-"+runID, token,
		"agent:premise:"+runID+"#1", "agent.premise",
		map[string]any{"premise": "/orchestrate CDT-884", "attempt": 1})
	if err != nil {
		t.Fatalf("premise intent: %v", err)
	}
	if _, err := m.Outcome(ctx, "node-agent-"+runID, token, seq, "agent.premise",
		map[string]any{"delivered": false, "attempt": 1, "error": cause,
			"no_turn_begin": true, "turn_begin_wait_s": waitS}); err != nil {
		t.Fatalf("premise outcome: %v", err)
	}
}

// seedPremiseDelivered journals the pair that closed on the witness — the reading
// the checks row must leave alone.
func seedPremiseDelivered(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	ctx := context.Background()
	m, token := seedRunningAs(t, eng, runID, "node-agent-"+runID)
	seq, _, err := m.Intent(ctx, "node-agent-"+runID, token,
		"agent:premise:"+runID+"#1", "agent.premise",
		map[string]any{"premise": "/orchestrate CDT-884", "attempt": 1})
	if err != nil {
		t.Fatalf("premise intent: %v", err)
	}
	if _, err := m.Outcome(ctx, "node-agent-"+runID, token, seq, "agent.premise",
		map[string]any{"delivered": true, "attempt": 1,
			"turn_begin_ts": journal.FormatTS(time.Now().UTC())}); err != nil {
		t.Fatalf("premise outcome: %v", err)
	}
}

// SPEC-044 ### CDT-884 AC9: the no-turn stall is a named reading on the existing
// run status/checks surface — no new event kind, no new halt reason. The row names
// the cause and the bound that passed; a premise that closed on the witness names
// nothing, and the served JSON carries the keys.
func TestChecksNamesTheNoTurnStallAndItsBound(t *testing.T) {
	eng := newEngineWideStall(t)
	ctx := context.Background()
	const cause = "no model turn began within 10s of the premise frame write: " +
		"the host streamed no turn-begin witness"
	seedPremiseNoTurn(t, eng, "r-noturn", cause, 10)
	seedPremiseDelivered(t, eng, "r-witness")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	checks, err := c.Checks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Check{}
	for _, ck := range checks {
		byID[ck.RunID] = ck
	}
	got := byID["r-noturn"]
	if !got.NoTurnBegin || got.NoTurnBeginCause != cause || got.NoTurnBeginWaitS != 10 {
		t.Errorf("r-noturn = %+v, want the no-turn reading with its cause and bound", got)
	}
	if live := byID["r-witness"]; live.NoTurnBegin || live.NoTurnBeginCause != "" ||
		live.NoTurnBeginWaitS != 0 {
		t.Errorf("r-witness = %+v, want no no-turn reading: a premise that began "+
			"its turn stalls nothing", live)
	}

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/checks"))
	if !strings.Contains(body, `"no_turn_begin":true`) ||
		!strings.Contains(body, `"no_turn_begin_wait_s":10`) ||
		!strings.Contains(body, "no model turn began within 10s") {
		t.Errorf("checks %s names no no-turn stall", body)
	}
	// The delivered premise carries no no-turn keys: the reading lands on the run
	// that has it, and is absent on every other row.
	if n := strings.Count(body, `"no_turn_begin"`); n != 1 {
		t.Errorf("no_turn_begin keys = %d, want the one stalled run: %s", n, body)
	}
}
