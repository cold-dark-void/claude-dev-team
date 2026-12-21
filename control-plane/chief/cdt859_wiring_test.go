package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-859 AC3's end-to-end wiring: a Chief built the way chiefd
// builds it — `chief.NewWithAdapter` over the adapter `hostadapter.New` builds
// over the real node agent — closes a finished idle run through
// `agent.Agent.CompleteFinished`. The default `FinishRun` rides the adapter's
// optional seam, so an adapter whose client carries no close verb fails every
// real finished close with ErrNoFinishedClose; the fake closes the other CDT-859
// tests install cannot catch that, and this test installs no fake at all.
func TestIdleTurnFinishedCloseReachesTheRealNodeAgent(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	f := cdt859FixSession(t, "sess-CDT-859")
	f.turnEndedIdle(turnEnd)
	f.chatOutput(assistantText("wrapping up\nOrchestration complete for CDT-859"))

	// The lease is the real agent's own identity: `completeRun` presents
	// `a.owner()`, the fence the run machine checks it against.
	owner := fmt.Sprintf("%s-%d", agent.Owner, os.Getpid())
	m := run.New(eng, "CDT-859")
	token, err := m.Claim(context.Background(), owner, "CDT-859", "orchestrate", "opus")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), owner, token, "opus"); err != nil {
		t.Fatal(err)
	}
	appendSeededEffect(t, eng, "CDT-859", agent.EffectStart,
		map[string]any{"command": "grok", "args": []string{"-p"}, "attempt": 1},
		"agent:start:CDT-859#1")
	appendSeededEffect(t, eng, "CDT-859", agent.EffectSession,
		map[string]any{"session_id": f.sid, "attempt": 1}, "agent:session:CDT-859#1")

	c := NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.Report = nil
	c.Now = func() time.Time { return turnEnd.Add(DefaultIdleTurnBound) }
	c.idleBound = DefaultIdleTurnBound
	c.gitRun = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", fmt.Errorf("test: no git in this fixture")
	}

	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 {
		t.Fatalf("findings = %+v, want the one idle run", found)
	}
	if found[0].FinishError != "" {
		t.Fatalf("the close failed: %q", found[0].FinishError)
	}
	if found[0].Finished != agent.SignalBanner {
		t.Fatalf("finished = %q, want the banner signal closed by the real agent",
			found[0].Finished)
	}
	st := stateOfRun(t, eng, "CDT-859")
	if st.Status != journal.StatusCompleted {
		t.Errorf("state = %s, want completed: the real agent's close order ran", st.Name())
	}
	var res struct {
		Signal  string `json:"signal"`
		Matched string `json:"matched"`
	}
	if len(st.Result) == 0 || json.Unmarshal(st.Result, &res) != nil ||
		res.Signal != agent.SignalBanner ||
		!strings.Contains(res.Matched, "Orchestration complete for CDT-859") {
		t.Errorf("terminal result = %s, want the banner signal and its evidence",
			string(st.Result))
	}
	// The flag is a running-session reading: the run the close completed is named
	// by its terminal state on the checks page, never by idle_turn (AC2).
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/checks"))
	if !strings.Contains(body, `"state":"completed"`) {
		t.Errorf("GET /v1/checks lost the completed state: %s", body)
	}
	if strings.Contains(body, `"idle_turn":true`) {
		t.Errorf("GET /v1/checks still serves idle_turn on the closed run: %s", body)
	}

	for _, r := range st.Repairs {
		if r.Target == idleTurnTarget {
			continue
		}
		t.Errorf("the close wrote an unexpected repair row: %+v", r)
	}
	if st.Halt != nil {
		t.Errorf("halt = %+v, want none: a finished run completes", st.Halt)
	}
}
