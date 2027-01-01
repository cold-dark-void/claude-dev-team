package agent

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt885CompletedIdleSink carries the additive completed-turn reading. The
// existing idle reading remains available so the gate can prove which reading
// wins after a client write or a session turn-begin.
type cdt885CompletedIdleSink struct {
	cdt874IdleSink
	completed      bool
	completedNamed bool
}

func (s *cdt885CompletedIdleSink) CompletedTurnIdle() (bool, bool) {
	return s.completed, s.completedNamed
}

// MUST/CDT-885 AC2/AC4: a client request-id write does not erase the fact that
// the last session turn ended completed. The completed-turn reading opens the
// correction gate even when the older idle latch was cleared by that write.
func TestCDT885CompletedTurnIdleSurvivesControlWrite(t *testing.T) {
	sink := &cdt885CompletedIdleSink{
		cdt874IdleSink: cdt874IdleSink{named: true, idleName: true, idle: false},
		completed:      true, completedNamed: true,
	}
	a := &Agent{Runner: Native{Stdout: sink}}
	if _, open := a.steerBoundaryOpen("CDT-885", "2026-12-25T10:00:00Z", false); !open {
		t.Fatal("completed-turn correction gate stayed closed after a control-frame write")
	}
}

// MUST/CDT-885 AC2: a real session turn-begin ends the completed-turn reading;
// an open turn is not an idle session even if the older latch still says idle.
func TestCDT885TurnBeginClosesCompletedTurnIdle(t *testing.T) {
	sink := &cdt885CompletedIdleSink{
		cdt874IdleSink: cdt874IdleSink{named: true, idleName: true, idle: false},
		completed:      false, completedNamed: true,
	}
	a := &Agent{Runner: Native{Stdout: sink}}
	if _, open := a.steerBoundaryOpen("CDT-885", "2026-12-25T10:00:00Z", false); open {
		t.Fatal("correction gate opened on a session that already began a new turn")
	}
}

// MUST/CDT-885 AC6: the additive completed-turn reading must not suppress the
// legacy idle gate after a cancelled turn. A cancelled turn still ended idle;
// only a client write or a new session turn clears that older reading.
func TestCDT885CancelledTurnKeepsLegacyIdleGate(t *testing.T) {
	sink := &cdt885CompletedIdleSink{
		cdt874IdleSink: cdt874IdleSink{named: true, idleName: true, idle: true},
		completed:      false, completedNamed: true,
	}
	a := &Agent{Runner: Native{Stdout: sink}}
	if _, open := a.steerBoundaryOpen("CDT-885", "2026-12-25T10:00:00Z", true); !open {
		t.Fatal("cancelled-turn legacy idle gate stayed closed")
	}
}

// MUST/CDT-885 AC4: a non-parked halt with a completed-turn session is the
// correction's resume door; the correction is queued for the live session's
// next prompt instead of being refused as not running.
func TestCDT885CompletedTurnCorrectionResumesHaltedRun(t *testing.T) {
	const runID = "CDT-885-HALTED"
	eng := newEngine(t)
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(context.Background(), deadOwner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDFile(runID, os.Getpid(), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(context.Background(), deadOwner, token, run.ReasonOperatorHalt, "stopped"); err != nil {
		t.Fatal(err)
	}
	sink := &cdt885CompletedIdleSink{
		cdt874IdleSink: cdt874IdleSink{named: true, idleName: true, idle: false},
		completed:      true, completedNamed: true,
	}
	a := nativeAgent()
	a.registerRunner(runID, Native{Stdout: sink, Stderr: io.Discard})
	if err := a.Steer(context.Background(), eng, runID, "continue after the completed turn"); err != nil {
		t.Fatalf("correction on a completed-turn halt: %v", err)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Fatalf("state after correction = %s, want running", got)
	}
	lines, err := readSteerLines(runID)
	if err != nil || len(lines) != 1 || lines[0].Message != "continue after the completed turn" {
		t.Fatalf("steer lines = %+v (err %v), want the queued correction", lines, err)
	}
}

// MUST/CDT-885 AC4: a completed-turn correction that cannot be written rides
// the SPEC-065 turn-begin window, not the five-minute generic queue bound.
func TestCDT885CompletedTurnCorrectionUsesTurnBeginQueueBound(t *testing.T) {
	const runID = "CDT-885-TURN-BEGIN-BOUND"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	a.SteerQueueWait = time.Hour
	a.PremiseTurnBeginWait = 100 * time.Millisecond
	base := time.Now().UTC().Truncate(time.Second)
	m.Now = func() time.Time { return base }
	clock := base.Add(a.PremiseTurnBeginWait)
	a.Now = func() time.Time { return clock }
	sink := &cdt885CompletedIdleSink{
		cdt874IdleSink: cdt874IdleSink{named: true, idleName: true},
		completed:      true, completedNamed: true,
	}
	a.registerRunner(runID, Native{Stdout: sink, Stderr: io.Discard})
	if _, _, err := m.Intent(context.Background(), a.owner(), *token,
		"agent:steer:"+runID+"#1", EffectSteer,
		map[string]any{"message": "continue after the completed turn"}); err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	if done, err := a.deliverSteers(context.Background(), m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v, %v), want (false, nil)", done, err)
	}
	e := steerPair(t, eng, runID, 1)
	if e.Pending() {
		t.Fatalf("completed-turn correction remained queued past the turn-begin window: %s", e.Outcome)
	}
	out := decodeSteerOutcome(t, e)
	if want := steerQueueBoundReason(a.PremiseTurnBeginWait); out.Error != want {
		t.Errorf("correction error = %q, want %q", out.Error, want)
	}
}

// MUST/CDT-885 AC6: the existing delivery bounds keep their production values.
func TestCDT885SteerBoundsKeepDefaults(t *testing.T) {
	if DefaultSteerAnswerWait != 5*time.Minute {
		t.Errorf("DefaultSteerAnswerWait = %s, want 5m0s", DefaultSteerAnswerWait)
	}
	if DefaultSteerQueueWait != 5*time.Minute {
		t.Errorf("DefaultSteerQueueWait = %s, want 5m0s", DefaultSteerQueueWait)
	}
}
