package chief

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// MUST/CDT-885 AC6: a resume carries every queued ordinary correction's text
// in journal order in the one prompt that starts the loaded session's turn.
func TestCDT885ResumeCarriesQueuedCorrectionsInOrder(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const runID = "CDT-885-RESUME"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, "sess-cdt885-resume", true)
	m := run.New(eng, runID)
	st, err := m.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i, message := range []string{"first queued correction", "second queued correction"} {
		_, _, err := m.Intent(context.Background(), st.Owner, st.Token,
			fmt.Sprintf("agent:steer:%s#%d", runID, i+1), agent.EffectSteer,
			map[string]any{"message": message})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Halt(context.Background(), st.Owner, st.Token, run.ReasonStalled, "watchdog"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Resume(context.Background(), runID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	prompt := callFor(t, ag, runID).Request.Continue
	first := strings.Index(prompt, "first queued correction")
	second := strings.Index(prompt, "second queued correction")
	if first < 0 || second < 0 || second <= first {
		t.Fatalf("resume prompt %q does not carry both corrections in order", prompt)
	}
}

// MUST/CDT-885 AC4: the resume prompt stays neutral and does not assert a
// model-specific stall on every loaded session.
func TestCDT885ContinuePromptStaysNeutral(t *testing.T) {
	prompt := continuePrompt(nil, "CDT-885", "CDT-885", "")
	if !strings.Contains(prompt, "session/load") || strings.Contains(prompt, "printed") || strings.Contains(prompt, "never text") {
		t.Errorf("continue prompt = %q, want neutral resume wording", prompt)
	}
}
