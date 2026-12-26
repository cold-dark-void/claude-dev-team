package chief

import (
	"context"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// MUST/CDT-885 AC7: halt, question, shipped, and completed end states do not
// turn a tool-less completed turn into a broken-chain stall.
func TestCDT885BrokenToolChainEndStateGuard(t *testing.T) {
	for _, tc := range []struct {
		name      string
		finished  string
		guardOnly bool
		setup     func(*testing.T, *journal.Engine, *cdt859Session, string, time.Time) *Chief
	}{
		{name: "halt card", setup: func(t *testing.T, eng *journal.Engine, f *cdt859Session, runID string, at time.Time) *Chief {
			st := stateOfRun(t, eng, runID)
			m := run.New(eng, runID)
			m.Now = func() time.Time { return at }
			if err := m.Halt(context.Background(), st.Owner, st.Token, run.ReasonWorkflowHalt, "plan-approve"); err != nil {
				t.Fatal(err)
			}
			return cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
		}},
		{name: "operator ask", setup: func(t *testing.T, eng *journal.Engine, f *cdt859Session, runID string, at time.Time) *Chief {
			st := stateOfRun(t, eng, runID)
			m := run.New(eng, runID)
			m.Now = func() time.Time { return at }
			if err := m.Halt(context.Background(), st.Owner, st.Token, run.ReasonOperatorAsk, "open question"); err != nil {
				t.Fatal(err)
			}
			return cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
		}},
		{name: "open ladder question", setup: func(t *testing.T, eng *journal.Engine, f *cdt859Session, runID string, at time.Time) *Chief {
			c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
			st := stateOfRun(t, eng, runID)
			_, landed, why, err := c.advanceRecoveryStep(context.Background(), st, RecoveryStepRequest{
				Ladder: LadderIdleTurn, Step: stepQuestion, Episode: "previous", Outcome: "asked", Detail: "open question",
			}, nil)
			if err != nil || !landed {
				t.Fatalf("seed question: landed=%v why=%s err=%v", landed, why, err)
			}
			return c
		}},
		{name: "shipped reading", finished: agent.SignalShipped, setup: func(t *testing.T, eng *journal.Engine, f *cdt859Session, runID string, at time.Time) *Chief {
			cdt859ShipCard(t, runID, runID, cardDecisionMerge, "auto", journal.FormatTS(at.Add(-time.Minute)))
			cdt859OriginRepo(t, "fix: v2.10.99 shipped reading ("+runID+")", "v2.10.99")
			c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
			cdt859RecordGit(c)
			return c
		}},
		{name: "completed run", guardOnly: true, setup: func(t *testing.T, eng *journal.Engine, f *cdt859Session, runID string, at time.Time) *Chief {
			st := stateOfRun(t, eng, runID)
			m := run.New(eng, runID)
			m.Now = func() time.Time { return at }
			if err := m.Complete(context.Background(), st.Owner, st.Token, nil, nil); err != nil {
				t.Fatal(err)
			}
			return cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
		}},
		{name: "completion banner", finished: agent.SignalBanner, setup: func(t *testing.T, eng *journal.Engine, f *cdt859Session, runID string, at time.Time) *Chief {
			f.chatOutput(assistantText("Orchestration complete for " + runID))
			return cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			at := cdt859Stamp(0)
			runID := "CDT-885-END-" + string(rune('A'+len(tc.name)))
			f := cdt859FixSession(t, "sess-"+runID)
			f.events(cdt885ToolLessTurn(at.Add(-time.Minute), at, sessionOutcomeCompleted)...)
			cdt860SeedHosted(t, eng, runID, f, at)
			c := tc.setup(t, eng, f, runID, at)
			if tc.guardOnly {
				// ScanIdleTurns reads only running runs. Exercise the completed
				// arm's guard directly instead of letting the scan filter it out.
				st := stateOfRun(t, eng, runID)
				live, err := c.sessionLiveness().Liveness(context.Background(), st)
				if err != nil {
					t.Fatal(err)
				}
				if !c.brokenChainEndState(context.Background(), st, live) {
					t.Fatal("completed run did not trip the broken-chain end-state guard")
				}
				return
			}
			var closer *cdt859Closer
			if tc.finished != "" {
				closer = &cdt859Closer{}
				c.FinishRun = closer.CompleteFinished
			}
			found, err := c.ScanIdleTurns(context.Background())
			if err != nil {
				t.Fatalf("ScanIdleTurns: %v", err)
			}
			if len(found) != 0 || len(idleTurnRows(t, eng, runID)) != 0 {
				t.Fatalf("findings = %+v, rows = %+v; want no broken-chain finding", found, idleTurnRows(t, eng, runID))
			}
			if tc.finished != "" {
				calls := closer.recorded()
				if len(calls) != 1 || calls[0].res.Signal != tc.finished {
					t.Fatalf("finished close calls = %+v, want one %s close", calls, tc.finished)
				}
			}
			checks, err := c.Checks(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for _, check := range checks {
				if check.RunID == runID && check.IdleTurn {
					t.Error("checks reading serves idle_turn for a legitimate end state")
				}
			}
			steps, err := c.RunIdleTurnLadder(context.Background())
			if err != nil || len(steps) != 0 {
				t.Fatalf("ladder steps = %+v, err=%v; want no continue", steps, err)
			}
		})
	}
}

// MUST/CDT-885 AC7: a newer mapped card is durable progress and clears the
// open-question guard before the broken-chain reading is suppressed.
func TestCDT885BrokenChainEndStateReadsCardProgress(t *testing.T) {
	eng := newEngine(t)
	at := cdt859Stamp(0)
	runID := "CDT-885-CARD-PROGRESS"
	f := cdt859FixSession(t, "sess-"+runID)
	f.events(cdt885ToolLessTurn(at.Add(-time.Minute), at, sessionOutcomeCompleted)...)
	cdt860SeedHosted(t, eng, runID, f, at)
	c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
	st := stateOfRun(t, eng, runID)
	_, landed, why, err := c.advanceRecoveryStep(context.Background(), st, RecoveryStepRequest{
		Ladder: LadderIdleTurn, Step: stepQuestion, Episode: "previous", Outcome: "asked", Detail: "open question",
	}, nil)
	if err != nil || !landed {
		t.Fatalf("seed question: landed=%v why=%s err=%v", landed, why, err)
	}
	cdt859ShipCard(t, runID, runID, cardDecisionRework, "auto", journal.FormatTS(at.Add(time.Minute)))
	st = stateOfRun(t, eng, runID)
	live, err := c.sessionLiveness().Liveness(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if c.brokenChainEndState(context.Background(), st, live) {
		t.Fatal("a newer mapped card did not clear the open-question end state")
	}
}
