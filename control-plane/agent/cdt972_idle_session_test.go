package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

type cdt972IdleSink struct {
	sessionID string
	answers   map[int][2]string
}

func (s *cdt972IdleSink) Write(p []byte) (int, error)  { return len(p), nil }
func (s *cdt972IdleSink) SessionID() string            { return s.sessionID }
func (s *cdt972IdleSink) ToolBoundary() (string, bool) { return "", true }
func (s *cdt972IdleSink) Idle() (bool, bool)           { return false, false }
func (s *cdt972IdleSink) SteerAnswer(id int) (string, string) {
	return s.answers[id][0], s.answers[id][1]
}

// MUST/CDT-972 AC1/AC6: a structured turn end opens delivery even when the
// capture's own write cleared its idle latch and its completed-turn half.
func TestCDT972StructuredIdleTurnDeliversWithoutCaptureLatch(t *testing.T) {
	const runID = "CDT-972-STRUCTURED-IDLE"
	const sessionID = "sess-972-structured-idle"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	base := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	clock := base.Add(2 * time.Minute)
	a.Now = func() time.Time { return clock }
	m.Now = a.Now
	a.SteerQueueWait = time.Minute
	a.SteerAnswerWait = time.Minute
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	a.SessionRoots = roots
	dir := cdt967TestSessionDir(t, roots, sessionID)
	lines := []string{
		`{"ts":"2027-01-01T05:00:00Z","type":"turn_started"}`,
		`{"ts":"2027-01-01T05:59:00Z","type":"turn_ended","outcome":"completed"}`,
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(lines[0]+"\n"+lines[1]+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sink := &cdt972IdleSink{sessionID: sessionID, answers: map[int][2]string{}}
	a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
	frame := acpPromptFrame(42, sessionID, "deliver to the structured idle session")
	_, _, err := m.Intent(context.Background(), a.owner(), *token, "agent:steer:"+runID+"#1", EffectSteer,
		map[string]any{"message": frame})
	if err != nil {
		t.Fatal(err)
	}
	if err := appendSteerLine(runID, 1, frame); err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	if done, err := a.deliverSteers(context.Background(), m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v, %v)", done, err)
	}
	if got := proc.got(); len(got) != 1 || got[0] != frame {
		t.Fatalf("structured idle frames = %q, want the correction once", got)
	}
	sink.answers = map[int][2]string{42: {journal.FormatTS(clock), ""}}
	if done, err := a.deliverSteers(context.Background(), m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers answer = (%v, %v)", done, err)
	}
	out := decodeSteerOutcome(t, steerPair(t, eng, runID, 1))
	if out.Delivered == nil || !*out.Delivered || !out.Injected {
		t.Fatalf("structured idle outcome = %+v, want delivered+injected", out)
	}
}

// MUST/CDT-972 AC1: the positive arm remains held while structured signals
// name a live turn; the idle fallback never turns that hold off.
func TestCDT972StructuredWorkingTurnStillHolds(t *testing.T) {
	const runID = "CDT-972-STRUCTURED-WORKING"
	const sessionID = "sess-972-structured-working"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	base := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	clock := base.Add(2 * time.Minute)
	a.Now = func() time.Time { return clock }
	m.Now = a.Now
	a.SteerQueueWait = time.Minute
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	a.SessionRoots = roots
	dir := cdt967TestSessionDir(t, roots, sessionID)
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(`{"ts":"2027-01-01T06:01:00Z","type":"turn_started"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sink := &cdt972IdleSink{sessionID: sessionID, answers: map[int][2]string{}}
	a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
	frame := acpPromptFrame(43, sessionID, "hold while the structured turn works")
	if _, _, err := m.Intent(context.Background(), a.owner(), *token, "agent:steer:"+runID+"#1", EffectSteer,
		map[string]any{"message": frame}); err != nil {
		t.Fatal(err)
	}
	if err := appendSteerLine(runID, 1, frame); err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	if done, err := a.deliverSteers(context.Background(), m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v, %v)", done, err)
	}
	if got := proc.got(); len(got) != 0 {
		t.Fatalf("working turn wrote frames = %q", got)
	}
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("working turn closed the correction: %s", e.Outcome)
	}
}
