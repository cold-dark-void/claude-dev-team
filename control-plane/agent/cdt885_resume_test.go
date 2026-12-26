package agent

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// cdt885ResumeSink adds the turn/echo witness seam to the existing ACP fake.
type cdt885ResumeSink struct {
	*acpCapture
	mu        sync.Mutex
	witnesses map[int]string
}

func (s *cdt885ResumeSink) ArmSteerWitness(int, string) {}
func (s *cdt885ResumeSink) MarkSteerWritten(int)        {}

func (s *cdt885ResumeSink) SteerWitness(requestID int) (string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stamp := s.witnesses[requestID]
	if stamp == "" {
		return "", 0
	}
	return stamp, requestID
}

func (s *cdt885ResumeSink) DisarmSteerAnswer(requestID int) {
	s.acpCapture.DisarmSteerAnswer(requestID)
	s.mu.Lock()
	delete(s.witnesses, requestID)
	s.mu.Unlock()
}

func (s *cdt885ResumeSink) witness(requestID int, stamp string) {
	s.mu.Lock()
	if s.witnesses == nil {
		s.witnesses = map[int]string{}
	}
	s.witnesses[requestID] = stamp
	s.mu.Unlock()
}

// MUST/CDT-885 AC5: a carried correction requires its complete marker line.
func TestCDT885ResumeCorrectionMarkerRequiresExactLine(t *testing.T) {
	st := &journal.State{Effects: []journal.RecordedEffect{{
		Seq: 7, Effect: EffectSteer, Intent: []byte(`{"message":"fix"}`),
	}}}
	for _, tc := range []struct {
		name   string
		prompt string
		want   int
	}{
		{name: "exact marker line", prompt: "resume\n\nDriver correction: fix", want: 1},
		{name: "longer correction line", prompt: "Driver correction: fix extra", want: 0},
		{name: "marker embedded in prose", prompt: "Please apply Driver correction: fix now", want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(resumeCarriedSteers(st, tc.prompt)); got != tc.want {
				t.Fatalf("carried corrections = %d, want %d", got, tc.want)
			}
		})
	}
}

// MUST/CDT-885 AC5: one resume prompt carries two queued corrections. Their
// shared turn witness closes both rows injected, and the steer leg writes no
// second session/prompt for either correction.
func TestCDT885ResumePromptSharesWitnessWithoutDuplicate(t *testing.T) {
	const runID = "CDT-885-RESUME-WITNESS"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	sink := &cdt885ResumeSink{acpCapture: &acpCapture{}}
	a.registerRunner(runID, Native{Stdout: sink, Stderr: io.Discard})
	var sd steerDelivery
	a.setSteerDelivery(runID, &sd)
	defer a.setSteerDelivery(runID, nil)

	for i, message := range []string{"first queued correction", "second queued correction"} {
		_, _, err := m.Intent(ctx, a.owner(), *token,
			"agent:steer:"+runID+"#"+string(rune('1'+i)), EffectSteer,
			map[string]any{"message": message})
		if err != nil {
			t.Fatal(err)
		}
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	cd := &continueDelivery{
		text: "resume prompt\n\nDriver correction: first queued correction\n\nDriver correction: second queued correction",
		frame: func(sessionID, text string, _ int) (string, bool) {
			return acpPromptFrame(20, sessionID, text), true
		},
	}
	if done, err := a.deliverContinue(ctx, m, *token, runID, proc, cd, "sess-cdt885"); !done || err != nil {
		t.Fatalf("deliverContinue = (%v, %v), want (true, nil)", done, err)
	}
	if frames := proc.got(); len(frames) != 1 {
		t.Fatalf("resume frames = %d, want one combined prompt", len(frames))
	}
	sink.witness(20, journal.FormatTS(time.Now().UTC()))
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v, %v), want (false, nil)", done, err)
	}
	for i := 1; i <= 2; i++ {
		e := steerPair(t, eng, runID, i)
		if e.Pending() {
			t.Errorf("correction #%d remains queued after the resume turn witness", i)
			continue
		}
		out := decodeSteerOutcome(t, e)
		if out.Delivered == nil || !*out.Delivered || !out.Injected || out.RequestID != 20 {
			t.Errorf("correction #%d outcome = %+v, want injected on request 20", i, out)
		}
	}
	if frames := proc.got(); len(frames) != 1 {
		t.Fatalf("frames after the witness = %d, want no duplicate session/prompt", len(frames))
	}
}
