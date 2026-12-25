package agent

// SPEC-054 ### CDT-912 AC2: the resume of a run halted premise_undelivered
// re-delivers the premise past a closed undelivered pair, and the resumed attempt
// closes it delivered:true on the host's turn-begin witness. The resumed session
// is owed its premise, so the resume carries the premise frame and no continue
// prompt — the journal records no agent.continue pair for it.
//
// Both undelivered close shapes are proved on the real path: the no-turn record
// (the host streamed no turn-begin witness) and the bare `delivered: false` of
// the bounded session-id settle. The proofs ride the pinned probe P-GK-PREMISE
// fake Grok ACP session (cdt884_premise_test.go); its reads file truncates at
// every child start, so what it holds after the resume is the resumed session's
// own history.

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// AC2: the resume past the no-turn record. Phase one is the silent host that
// takes the premise frame and streams no witness; phase two is the recording's
// own turn, which begins.
func TestTheResumeOfAPremiseUndeliveredRunReSendsThePremise(t *testing.T) {
	const runID = "CDT-912"
	eng := newEngine(t)

	// Phase one: the premise frame lands, no turn begins, the pair closes
	// undelivered, and the run halts premise_undelivered.
	first, _, req, _ := premiseSeam(t, runID, "silent", 300*time.Millisecond)
	done := supervise(t, first, eng, req)
	waitsFor(t, "the premise pair closing undelivered", func() bool {
		return premisePairClosed(t, eng, runID, `"delivered":false`)
	})
	waitsFor(t, "the premise_undelivered halt", func() bool {
		return state(t, eng, runID).Name() == "halted:"+run.ReasonPremiseUndelivered
	})
	if err := <-done; !isPremiseHalt(err) {
		t.Fatalf("supervise err = %v, want the premise-undelivered halt", err)
	}
	closed := premisePair(t, eng, runID)
	if !strings.Contains(string(closed.Outcome), `"no_turn_begin":true`) {
		t.Fatalf("the closed pair %s is not the no-turn record the resume rides past",
			closed.Outcome)
	}

	assertPremiseResend(t, eng, runID)
}

// AC2 with the other undelivered close: a premise the session never captured —
// the bounded session-id settle closes the pair `{"delivered":false,"attempt":1,
// "error":…}` with no `no_turn_begin` marker at all. That close names no
// delivery either, so the resumed attempt re-sends the premise instead of
// settling on it (Tech Lead F1).
func TestTheResumeReSendsThePremisePastTheBareUndeliveredClose(t *testing.T) {
	const runID = "CDT-912-B"
	eng := newEngine(t)

	// Phase one: a host that captures no session id within the bound. The pair
	// closes undelivered at the session wait and the run halts
	// premise_undelivered — the halt settlePrompt leaves is the bare close.
	first := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond}
	req := startReq(runID, "sleep 30")
	req.Ticket = runID
	req.Premise = premiseText
	req.PremiseFrame = premiseTestFrame
	done := supervise(t, first, eng, req)
	if err := <-done; !isPremiseHalt(err) {
		t.Fatalf("supervise err = %v, want the premise-undelivered halt", err)
	}
	closed := premisePair(t, eng, runID)
	if closed.Pending() || !strings.Contains(string(closed.Outcome), `"delivered":false`) {
		t.Fatalf("the closed pair = %+v, want the bare undelivered record", closed)
	}
	if strings.Contains(string(closed.Outcome), `"no_turn_begin"`) {
		t.Fatalf("the seeded close %s is the no-turn record, not the session-wait settle",
			closed.Outcome)
	}
	if got := state(t, eng, runID).Name(); got != "halted:"+run.ReasonPremiseUndelivered {
		t.Fatalf("state = %s, want halted:%s", got, run.ReasonPremiseUndelivered)
	}

	assertPremiseResend(t, eng, runID)
}

// assertPremiseResend runs the resume phase both AC2 proofs share: the operator's
// resume of the halted run on the host whose turn begins, then the readings that
// name the re-send — the second pair closed delivered:true on the witness, the
// resumed session's history holding the premise alone, and no continue pair.
func assertPremiseResend(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()

	second, _, resumeReq, reads := premiseSeam(t, runID, "witness", 0)
	resumeReq.OperatorResume = true
	resumed := supervise(t, second, eng, resumeReq)

	key2 := "agent:premise:" + runID + "#2"
	waitsFor(t, "the resumed attempt's premise pair closing delivered", func() bool {
		for _, e := range state(t, eng, runID).Effects {
			if e.Key == key2 {
				return !e.Pending() && strings.Contains(string(e.Outcome), `"delivered":true`)
			}
		}
		return false
	})
	e2 := effectByKey(t, eng, runID, key2)
	if !strings.Contains(string(e2.Outcome), `"turn_begin_ts":"`) {
		t.Errorf("the resumed pair %s closes delivered:true with no turn-begin stamp",
			e2.Outcome)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 4 {
		t.Errorf("agent.premise rows = %d, want the two pairs: the undelivered record and "+
			"the resumed delivery", n)
	}

	// The resumed session's own history: the premise is its first and only prompt,
	// and no continue prompt reached it.
	var prompts []string
	for _, l := range readsOf(t, reads) {
		if strings.Contains(l, `"method":"session/prompt"`) {
			prompts = append(prompts, l)
		}
	}
	if len(prompts) != 1 {
		t.Fatalf("the resumed session received %d prompt frames, want the premise alone: %v",
			len(prompts), prompts)
	}
	if got := promptText(t, prompts[0]); got != premiseText {
		t.Errorf("the resumed session's first prompt = %q, want the journaled premise "+
			"exactly: %q", got, premiseText)
	}
	if strings.Contains(prompts[0], "Chief unloaded") {
		t.Errorf("the resumed session's first prompt %q carries the continue prompt; the "+
			"session that never took its premise is owed the premise (AC2)", prompts[0])
	}
	if n := countEffectRows(t, eng, runID, EffectContinue); n != 0 {
		t.Errorf("agent.continue rows = %d, want none: the premise resume writes no "+
			"continue pair", n)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state after the resume = %s, want running", got)
	}

	if err := second.Stop(context.Background(), eng, runID, time.Second); err != nil &&
		!errors.Is(err, ErrNotRunning) {
		t.Errorf("stop the resumed run: %v", err)
	}
	select {
	case <-resumed:
	case <-time.After(10 * time.Second):
		t.Error("the resumed supervision never ended")
	}
}

// readsOf answers the non-empty lines of one child's frame-record file.
func readsOf(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the resumed child's frame record: %v", err)
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
