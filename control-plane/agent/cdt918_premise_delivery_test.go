package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// CDT-918 AC1: the composed premise is on the claim before the first frame,
// and the fake P-GK-PREMISE host receives that exact text after session capture.
func TestCDT918ClaimPremiseIsDurableAndDelivered(t *testing.T) {
	const runID = "CDT-918-DURABLE"
	r := startCDT909Run(t, runID, time.Minute)
	t.Cleanup(func() { r.close(t, runID) })

	waitsFor(t, "the captured session's premise frame", func() bool {
		return len(r.prompts(t)) == 1
	})
	events, err := r.eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var claim journal.ClaimPayload
	found := false
	for _, ev := range events {
		if ev.Kind != journal.KindRunClaimed {
			continue
		}
		if err := json.Unmarshal(ev.Payload, &claim); err != nil {
			t.Fatal(err)
		}
		found = true
	}
	if !found || claim.Premise != premiseText {
		t.Fatalf("run_claimed premise = %q, want %q", claim.Premise, premiseText)
	}
	if got := state(t, r.eng, runID).Premise; got != premiseText {
		t.Fatalf("replayed claim premise = %q, want %q", got, premiseText)
	}

	r.gate.open()
	waitsFor(t, "the exact premise closing on the turn witness", func() bool {
		return premisePairClosed(t, r.eng, runID, `"delivered":true`)
	})
	prompts := r.prompts(t)
	if len(prompts) != 1 || promptText(t, prompts[0]) != premiseText {
		t.Fatalf("host prompts = %v, want one exact composed premise", prompts)
	}
}

// CDT-918 AC1(b): the unchanged injected turn-begin bound closes the premise
// undelivered and names that bound on the halt.
func TestCDT918NoTurnHaltsAtTheInjectedBound(t *testing.T) {
	const runID = "CDT-918-BOUND"
	const bound = 45 * time.Second
	r := startCDT909Run(t, runID, bound)
	t.Cleanup(func() { r.close(t, runID) })
	waitsFor(t, "the premise frame write", func() bool {
		return len(r.prompts(t)) == 1
	})
	r.advance(bound + time.Second)
	waitsFor(t, "the premise_undelivered halt", func() bool {
		return state(t, r.eng, runID).Name() == "halted:"+run.ReasonPremiseUndelivered
	})
	pair := premisePair(t, r.eng, runID)
	if pair.Pending() || !strings.Contains(string(pair.Outcome), `"delivered":false`) ||
		!strings.Contains(string(pair.Outcome), "45s") {
		t.Fatalf("premise outcome = %s, want delivered:false naming 45s", pair.Outcome)
	}
	if got := state(t, r.eng, runID).Halt.Detail; !strings.Contains(got, "45s") {
		t.Fatalf("halt detail = %q, want the injected bound", got)
	}
}

// CDT-918 AC1(d): a ticket run with a renderer but no premise text closes the
// missing premise instead of settling silently; no renderer keeps the ride-on.
func TestCDT918MissingPremiseClosesAndHalts(t *testing.T) {
	const runID = "CDT-918-MISSING"
	a, _, req, _ := premiseSeam(t, runID, "silent", time.Minute)
	a.Now = cdt909Now().now
	req.Premise = ""
	eng := newEngine(t)
	done := supervise(t, a, eng, req)
	waitsFor(t, "the missing-premise halt", func() bool {
		return state(t, eng, runID).Name() == "halted:"+run.ReasonPremiseUndelivered
	})
	if err := <-done; !isPremiseHalt(err) {
		t.Fatalf("supervise err = %v, want premise_undelivered", err)
	}
	pair := premisePair(t, eng, runID)
	if pair.Pending() || !strings.Contains(string(pair.Outcome), `"delivered":false`) ||
		!strings.Contains(string(pair.Outcome), "missing premise") {
		t.Fatalf("premise outcome = %s, want delivered:false naming missing premise", pair.Outcome)
	}
	if got := state(t, eng, runID).Halt.Detail; !strings.Contains(got, "missing premise") {
		t.Fatalf("halt detail = %q, want missing premise", got)
	}
}

// CDT-918 AC1: a durable claim does not create a premise row when no renderer exists.
func TestCDT918NoRendererKeepsRideOn(t *testing.T) {
	const runID = "CDT-918-NO-RENDERER"
	eng := newEngine(t)
	req := startReq(runID, "sleep 0.2")
	req.Ticket = runID
	req.Premise = ""
	a := nativeAgent()
	m := run.New(eng, runID)
	if _, err := m.ClaimWithPremise(t.Context(), a.owner(), req.Ticket, req.Workflow,
		req.Model, premiseText); err != nil {
		t.Fatal(err)
	}
	if err := a.Supervise(t.Context(), eng, req); err != nil {
		t.Fatalf("supervise without a renderer: %v", err)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 0 {
		t.Errorf("premise rows = %d, want none for a start with no renderer", n)
	}
	if got := state(t, eng, runID).Name(); got != "completed" {
		t.Errorf("state = %s, want the shipped ride-on completion", got)
	}
}

// CDT-918 AC4: an ordinary resume keeps its shipped first-turn behavior.
func TestCDT918ResumeSuppressesPremiseFallbackKeepsShippedRideOn(t *testing.T) {
	const runID = "CDT-918-RESUME-RIDE-ON"
	clock := cdt909Now()
	a, _, req, _ := premiseSeam(t, runID, "witness", time.Minute)
	a.Now = clock.now
	eng := newEngine(t)
	m := run.New(eng, runID)
	token, err := m.ClaimWithPremise(context.Background(), a.owner(), runID,
		"orchestrate", "sonnet", premiseText)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), a.owner(), token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(context.Background(), a.owner(), token, run.ReasonStalled, "seed"); err != nil {
		t.Fatal(err)
	}
	req.Premise = ""
	req.OperatorResume = true
	req.ResumeSuppressesPremiseFallback = true
	done := supervise(t, a, eng, req)
	r := &premiseRun{eng: eng, a: a, done: done}
	t.Cleanup(func() { r.close(t, runID) })
	waitsFor(t, "the resumed run to ride on", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	clock.advance(time.Second)
	time.Sleep(150 * time.Millisecond)
	if got := state(t, eng, runID).Name(); got == "halted:"+run.ReasonPremiseUndelivered {
		t.Fatalf("state = %s, want the shipped resume ride-on", got)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 0 {
		t.Errorf("premise rows = %d, want none when the resume owns the first turn", n)
	}
}

// CDT-912's continue-prompt fallback remains the first turn when a resume has
// no spawn premise, even if the old claim carries a durable route premise.
func TestCDT918ContinuePromptKeepsShippedResumeFallback(t *testing.T) {
	for _, tc := range []struct {
		name         string
		claimPremise string
	}{
		{name: "empty claim"},
		{name: "durable claim", claimPremise: premiseText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const runID = "CDT-918-CONTINUE"
			a, cap, req, reads := premiseSeam(t, runID, "witness", time.Minute)
			eng := newEngine(t)
			if tc.claimPremise != "" {
				m := run.New(eng, runID)
				token, err := m.ClaimWithPremise(context.Background(), a.owner(), runID,
					"orchestrate", "sonnet", tc.claimPremise)
				if err != nil {
					t.Fatal(err)
				}
				if err := m.Start(context.Background(), a.owner(), token, "sonnet"); err != nil {
					t.Fatal(err)
				}
				if err := m.Halt(context.Background(), a.owner(), token, run.ReasonStalled, "seed"); err != nil {
					t.Fatal(err)
				}
			}
			req.Premise = ""
			req.OperatorResume = true
			req.Continue = "the shipped resume continue prompt"
			req.ContinueFrame = acpPremiseFrame
			done := supervise(t, a, eng, req)
			r := &premiseRun{eng: eng, a: a, cap: cap, reads: reads, done: done}
			t.Cleanup(func() { r.close(t, runID) })
			waitsFor(t, "the continue prompt instead of a premise halt", func() bool {
				return len(r.prompts(t)) == 1
			})
			prompts := r.prompts(t)
			if got := promptText(t, prompts[0]); got != req.Continue {
				t.Fatalf("first prompt = %q, want the continue prompt %q", got, req.Continue)
			}
			if n := countEffectRows(t, eng, runID, EffectPremise); n != 0 {
				t.Errorf("premise rows = %d, want the continue path to own the first turn", n)
			}
			if got := state(t, eng, runID).Name(); got == "halted:"+run.ReasonPremiseUndelivered {
				t.Fatalf("state = %s, want the shipped continue fallback", got)
			}
		})
	}
}
