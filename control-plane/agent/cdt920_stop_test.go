package agent

import (
	"context"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt920CountRows(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range events {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

func TestCDT920StopAcceptsEveryNonTerminalState(t *testing.T) {
	for _, reason := range journal.HaltReasons {
		t.Run(reason, func(t *testing.T) {
			eng := newEngine(t)
			a := nativeAgent()
			const runID = "CDT-920-STOP"
			m := run.New(eng, runID)
			token, err := m.Claim(context.Background(), "runner-a", runID, "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(context.Background(), "runner-a", token, "sonnet"); err != nil {
				t.Fatal(err)
			}
			if err := m.Halt(context.Background(), "runner-a", token, reason, "fixture"); err != nil {
				t.Fatal(err)
			}
			if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
				t.Fatalf("Stop from halted:%s: %v", reason, err)
			}
			if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
				t.Fatalf("state = %s, want halted:operator_halt", got)
			}
			if reason == run.ReasonOperatorHalt {
				if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
					t.Fatalf("idempotent Stop: %v", err)
				}
				if got := cdt920CountRows(t, eng, runID, journal.KindRunHalted); got != 1 {
					t.Fatalf("halt rows = %d, want one", got)
				}
			}
		})
	}

	for _, tc := range []struct {
		name  string
		claim bool
		start bool
		park  bool
	}{
		{name: "claimed", claim: true},
		{name: "running", claim: true, start: true},
		{name: "suspended", claim: true, start: true, park: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			a := nativeAgent()
			runID := "CDT-920-STOP-" + tc.name
			m := run.New(eng, runID)
			token, err := m.Claim(context.Background(), "runner-a", runID, "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			if tc.start {
				if err := m.Start(context.Background(), "runner-a", token, "sonnet"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.park {
				if err := m.SuspendClose(context.Background(), "runner-a", token, 0, "", nil, journal.SuspendPayload{}); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
				t.Fatalf("Stop from %s: %v", tc.name, err)
			}
			if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
				t.Fatalf("state = %s, want halted:operator_halt", got)
			}
		})
	}
}

// CDT-920 AC6: a release-watch episode carries repair rows and no claim row
// (state `new`). Stop claims it and lands halted:operator_halt.
func TestCDT920StopAcceptsReleaseWatchStateNew(t *testing.T) {
	eng := newEngine(t)
	a := nativeAgent()
	const runID = "postrelease:v9.9.9"
	ev, err := journal.NewEvent(runID, journal.KindRepair, journal.RepairPayload{
		Target: "postrelease:deploy", Observation: `{"step":"deploy","outcome":"spawned"}`,
		Action: "the post-release watch ran deploy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if got := state(t, eng, runID).Name(); got != "new" {
		t.Fatalf("seeded episode = %s, want new", got)
	}
	if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Fatalf("Stop from new: %v", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "halted:operator_halt" || st.Halt == nil || st.Halt.Remaining != 0 {
		t.Fatalf("state = %s halt %+v, want halted:operator_halt with zero remaining",
			st.Name(), st.Halt)
	}
	if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Fatalf("idempotent Stop: %v", err)
	}
	if got := cdt920CountRows(t, eng, runID, journal.KindRunHalted); got != 1 {
		t.Fatalf("halt rows = %d, want one", got)
	}
}

func TestCDT920StopStillRefusesTerminalStates(t *testing.T) {
	for _, terminal := range []string{"completed", "failed"} {
		t.Run(terminal, func(t *testing.T) {
			eng := newEngine(t)
			a := nativeAgent()
			const runID = "CDT-920-TERMINAL"
			m := run.New(eng, runID)
			token, err := m.Claim(context.Background(), "runner-a", runID, "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(context.Background(), "runner-a", token, "sonnet"); err != nil {
				t.Fatal(err)
			}
			if terminal == "completed" {
				err = m.Complete(context.Background(), "runner-a", token, nil, nil)
			} else {
				err = m.Fail(context.Background(), "runner-a", token, "failed")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Stop(context.Background(), eng, runID, time.Second); err == nil {
				t.Fatalf("Stop from %s succeeded, want refusal", terminal)
			}
		})
	}
}

func TestCDT920OperatorHaltCanBeStoppedAgainAfterResume(t *testing.T) {
	eng := newEngine(t)
	a := nativeAgent()
	const runID = "CDT-920-RESTART"
	m := run.New(eng, runID)
	token, err := m.Claim(context.Background(), "runner-a", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), "runner-a", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Fatal(err)
	}
	st := state(t, eng, runID)
	if st.Halt == nil || st.Halt.Remaining != 0 {
		t.Fatalf("first halt = %+v, want zero remaining", st.Halt)
	}
	if err := m.Resume(context.Background(), st.Owner, st.Token); err != nil {
		t.Fatalf("resume after operator halt: %v", err)
	}
	if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Fatalf("second Stop after resume: %v", err)
	}
	st = state(t, eng, runID)
	if st.Name() != "halted:operator_halt" || st.Halt == nil || st.Halt.Remaining != 0 {
		t.Fatalf("second halt = %+v, want operator_halt with zero remaining", st.Halt)
	}
	if _, err := eng.RunState(context.Background(), runID); err != nil {
		t.Fatalf("replay after second stop: %v", err)
	}
}
