package chief

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// MUST/CDT-972 AC1: a halted session whose structured records say turn_ended
// delivers on the next tick, even after the capture's own write cleared both
// idle readings. No replacement runner or correction-restart repair is owed.
func TestCDT972HaltedStructuredIdleCorrectionDeliversWithoutRestart(t *testing.T) {
	const runID = "grok-cdt-972-idle-halted"
	const message = "CDT-972 deliver the halted idle correction"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	premiseOut := filepath.Join(dir, "premise.txt")
	steerOut := filepath.Join(dir, "steer.txt")
	echoOut := filepath.Join(dir, "echo.txt")
	idleOut := filepath.Join(dir, "idle.marker")
	t.Setenv("CDT874_PREMISE_OUT", premiseOut)
	t.Setenv("CDT874_STEER_OUT", steerOut)
	t.Setenv("CDT874_ECHO_OUT", echoOut)
	t.Setenv("CDT874_IDLE_OUT", idleOut)
	c, seam := cdt874IdleChief(t, eng, runID, cdt874IdlePrelude()+cdt874IdleTail())
	home := t.TempDir()
	cwd := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return cwd, nil },
	}
	seam.A.SessionRoots = roots
	savedRoots := outputRoots
	outputRoots = transcriptRoots{home: roots.Home, cwd: roots.Cwd}
	t.Cleanup(func() { outputRoots = savedRoots })
	seam.A.SteerQueueWait = 100 * time.Millisecond
	seam.A.SteerAnswerWait = time.Second
	cdt855Start(t, eng, c, runID, idleOut)
	cdt874IdleAwaitWanted(t, seam, runID, true)

	st := stateOfRun(t, eng, runID)
	if err := c.haltRun(context.Background(), st, run.ReasonWorkflowHalt, "CDT-972 idle halt fixture"); err != nil {
		t.Fatal(err)
	}
	sessionID := SessionIDFromEvents(eventsOf(t, eng, runID))
	sessionDir := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	events := cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(time.Now().Add(-time.Hour)), "") + "\n" +
		cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(time.Now().Add(-time.Minute)), sessionOutcomeCompleted) + "\n"
	if err := os.WriteFile(filepath.Join(sessionDir, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	cap := seam.capture(runID)
	cap.NoteIdle(true)
	cap.NoteRequestID(999)
	beforeStarts := 0
	for _, e := range stateOfRun(t, eng, runID).Effects {
		if e.Effect == agent.EffectStart {
			beforeStarts++
		}
	}

	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	if err := c.Correct(context.Background(), CorrectRequest{RunID: runID, Message: message}); err != nil {
		t.Fatalf("Correct: %v", err)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)
	if len(got) != 1 || got[0].Message == "" {
		t.Fatalf("corrections = %+v, want one injected correction", got)
	}
	after := stateOfRun(t, eng, runID)
	starts := 0
	for _, e := range after.Effects {
		if e.Effect == agent.EffectStart {
			starts++
		}
		if e.Effect == agent.EffectSuspend {
			t.Fatalf("idle correction wrote agent.suspend: %+v", e)
		}
	}
	if starts != beforeStarts {
		t.Fatalf("agent.start rows = %d, want %d (no restart)", starts, beforeStarts)
	}
	for _, repair := range after.Repairs {
		if repair.Target == cdt958CorrectionRestartTarget+"restart" {
			t.Fatalf("idle correction wrote a restart repair: %+v", repair)
		}
	}
	for _, ev := range eventsOf(t, eng, runID) {
		if ev.Kind == journal.KindRunSuspended {
			t.Fatalf("idle correction wrote run_suspended: %+v", ev)
		}
	}
	if after.Halt != nil && after.Halt.Reason == run.ReasonStalled {
		t.Fatalf("idle correction landed halted:stalled: %+v", after.Halt)
	}
}
