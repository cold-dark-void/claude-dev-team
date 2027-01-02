package chief

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

const cdt918Premise = "/orchestrate CDT-918 --tier=light --council-tier=full --autopilot=patch"

func cdt918SeedRunning(t *testing.T, eng *journal.Engine, runID, ticket, premise, sessionID string) {
	cdt918SeedRunningOnHost(t, eng, runID, ticket, premise, sessionID, "grok")
}

func cdt918SeedRunningOnHost(t *testing.T, eng *journal.Engine, runID, ticket, premise, sessionID, command string) {
	t.Helper()
	m := run.New(eng, runID)
	token, err := m.ClaimWithPremise(context.Background(), takeoverOwner, ticket,
		"orchestrate", takeoverModel, premise)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(context.Background(), takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, command)
	if sessionID != "" {
		seedSessionRow(t, eng, runID, sessionID, true)
	}
}

func cdt918SeedWithoutPID(t *testing.T, eng *journal.Engine, runID, ticket string) {
	t.Helper()
	m := run.New(eng, runID)
	token, err := m.ClaimWithPremise(context.Background(), takeoverOwner, ticket,
		"orchestrate", takeoverModel, cdt918Premise)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), takeoverOwner, token, takeoverModel); err != nil {
		t.Fatal(err)
	}
	appendSeededEffect(t, eng, runID, agent.EffectStart,
		map[string]any{"command": "grok", "args": []string{}, "attempt": 1, "pid": 0},
		"agent:start:"+runID+"#1")
}

func cdt918Halt(t *testing.T, eng *journal.Engine, runID, reason string) {
	t.Helper()
	st := stateOfRun(t, eng, runID)
	if err := run.New(eng, runID).Halt(context.Background(), st.Owner, st.Token, reason,
		"CDT-918 fixture halt"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
}

type cdt918SteerAgent struct {
	*actionsAgent
	mu     sync.Mutex
	frames []string
	err    error
}

func (a *cdt918SteerAgent) Steer(_ context.Context, _ *journal.Engine, _, message string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frames = append(a.frames, message)
	return a.err
}

func (a *cdt918SteerAgent) recordedFrames() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.frames...)
}

func cdt918SteerChief(t *testing.T, eng *journal.Engine, ag *cdt918SteerAgent) *Chief {
	t.Helper()
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: ag},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 5 * time.Second
	c.baseCtx = context.WithValue(context.Background(), actionsBaseKey, true)
	return c
}

// AC2: a running run past the unchanged bound gets one exact-premise steer,
// then one question; ticks and a restart do not repeat either step.
func TestCDT918PremiseLadderResendsOnceThenAsks(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	ag := &cdt918SteerAgent{actionsAgent: base}
	c := cdt918SteerChief(t, eng, ag)
	const runID = "CDT-918-LADDER"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
	at := time.Now().UTC()
	c.Now = func() time.Time { return at }
	at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)

	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil {
		t.Fatalf("ScanPremiseUndelivered: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepPremiseResend || steps[0].Outcome != "sent" {
		t.Fatalf("first pass = %+v, want one premise resend", steps)
	}
	frames := ag.recordedFrames()
	if len(frames) != 1 || !strings.Contains(frames[0], cdt918Premise) ||
		!strings.Contains(frames[0], "sess-918") {
		t.Fatalf("steer frames = %v, want the exact premise addressed to sess-918", frames)
	}
	if steps, err = c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
		t.Fatalf("re-tick = %+v, %v; want no duplicate resend", steps, err)
	}

	at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)
	steps, err = c.ScanPremiseUndelivered(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("second bound = %+v, want one operator question", steps)
	}
	if rows := recoveryStepsOf(stateOfRun(t, eng, runID)); len(rows) != 2 {
		t.Fatalf("repair rows = %+v, want resend and question", rows)
	}
	restarted := cdt918SteerChief(t, eng, ag)
	restarted.Now = c.Now
	if steps, err = restarted.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
		t.Fatalf("restart pass = %+v, %v; want the journaled episode unchanged", steps, err)
	}
	if len(ag.recordedFrames()) != 1 {
		t.Errorf("steer count = %d, want one across ticks and restart", len(ag.recordedFrames()))
	}
}

// AC2: a halted premise_undelivered run uses the shipped resume path and the
// durable claim premise, with no invented continue prompt.
func TestCDT918HaltedPremiseResendUsesShippedResume(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	c := newActionsChief(t, eng, base)
	const runID = "CDT-918-HALTED"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918-halted")
	cdt918Halt(t, eng, runID, run.ReasonPremiseUndelivered)

	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepPremiseResend || steps[0].Outcome != "resumed" {
		t.Fatalf("halted pass = %+v, want one resumed premise", steps)
	}
	calls := base.recorded()
	if len(calls) != 1 || calls[0].Request.Premise != cdt918Premise || calls[0].Request.Continue != "" {
		t.Fatalf("resume calls = %+v, want exact claim premise and no continue prompt", calls)
	}
}

func TestCDT918HaltedPremiseResendUsesRowText(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	c := newActionsChief(t, eng, base)
	const runID = "CDT-918-HALTED-ROW"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918-halted")
	seedPremiseUndeliveredPair(t, eng, runID, "the row's exact premise")
	cdt918Halt(t, eng, runID, run.ReasonPremiseUndelivered)
	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepPremiseResend || steps[0].Outcome != "resumed" {
		t.Fatalf("halted pass = %+v, want one resumed premise", steps)
	}
	calls := base.recorded()
	if len(calls) != 1 || calls[0].Request.Premise != "the row's exact premise" {
		t.Fatalf("resume calls = %+v, want the closed row's exact premise", calls)
	}
}

// AC2 negative arms: no captured session and another halt reason stay on their
// shipped paths; a missing premise asks for it instead of inventing text.
func TestCDT918PremiseLadderNegativeArms(t *testing.T) {
	t.Run("no captured session", func(t *testing.T) {
		eng := newEngine(t)
		base := &actionsAgent{}
		ag := &cdt918SteerAgent{actionsAgent: base}
		c := cdt918SteerChief(t, eng, ag)
		const runID = "CDT-918-NO-SESSION"
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "")
		at := time.Now().UTC()
		c.Now = func() time.Time { return at }
		at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)
		if steps, err := c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
			t.Fatalf("steps = %+v, %v; want no action", steps, err)
		}
	})
	t.Run("another halt", func(t *testing.T) {
		eng := newEngine(t)
		base := &actionsAgent{}
		c := newActionsChief(t, eng, base)
		const runID = "CDT-918-OTHER-HALT"
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
		cdt918Halt(t, eng, runID, run.ReasonStalled)
		if steps, err := c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
			t.Fatalf("steps = %+v, %v; want no action", steps, err)
		}
	})
	t.Run("missing premise", func(t *testing.T) {
		eng := newEngine(t)
		base := &actionsAgent{}
		ag := &cdt918SteerAgent{actionsAgent: base}
		c := cdt918SteerChief(t, eng, ag)
		const runID = "CDT-918-NO-PREMISE"
		cdt918SeedRunning(t, eng, runID, runID, "", "sess-918")
		at := time.Now().UTC()
		c.Now = func() time.Time { return at }
		at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)
		steps, err := c.ScanPremiseUndelivered(context.Background())
		if err != nil || len(steps) != 1 || steps[0].Step != stepQuestion ||
			!strings.Contains(steps[0].Detail, "missing premise") {
			t.Fatalf("steps = %+v, %v; want a missing-premise question", steps, err)
		}
		if len(ag.recordedFrames()) != 0 {
			t.Errorf("invented premise sent: %v", ag.recordedFrames())
		}
	})
}

func TestCDT918PremiseSessionFallsBackToIntent(t *testing.T) {
	st := &journal.State{Effects: []journal.RecordedEffect{{
		Effect:  agent.EffectSession,
		Intent:  json.RawMessage(`{"session_id":"sess-918","attempt":2}`),
		Outcome: json.RawMessage(`{"session_id":"sess-918","delivered":true}`), OutcomeSeq: 2,
		TS: "2026-12-26T00:00:00Z", OutcomeTS: "2026-12-26T00:00:01Z",
	}}}
	got := premiseSessionFromState(st)
	if got.id != "sess-918" || got.attempt != 2 || got.stamp != "2026-12-26T00:00:01Z" {
		t.Fatalf("session reading = %+v, want the intent's captured session", got)
	}
}

// CDT-918 AC2 negative arms: delivered, suspended, and terminal runs receive no resend.
func TestCDT918PremiseLadderSkipsDeliveredAndInactiveRuns(t *testing.T) {
	t.Run("delivered premise", func(t *testing.T) {
		eng := newEngine(t)
		ag := &cdt918SteerAgent{actionsAgent: &actionsAgent{}}
		c := cdt918SteerChief(t, eng, ag)
		const runID = "CDT-918-DELIVERED"
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
		seedPremisePair(t, eng, runID, cdt918Premise, map[string]any{
			"delivered": true, "attempt": 1,
		})
		if steps, err := c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
			t.Fatalf("steps = %+v, %v; want no resend after delivery", steps, err)
		}
	})
	t.Run("suspended run", func(t *testing.T) {
		eng := newEngine(t)
		ag := &cdt918SteerAgent{actionsAgent: &actionsAgent{}}
		c := cdt918SteerChief(t, eng, ag)
		const runID = "CDT-918-SUSPENDED"
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
		st := stateOfRun(t, eng, runID)
		if err := run.New(eng, runID).SuspendClose(context.Background(), st.Owner, st.Token,
			0, "", nil, journal.SuspendPayload{}); err != nil {
			t.Fatal(err)
		}
		if steps, err := c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
			t.Fatalf("steps = %+v, %v; want no action on a suspended run", steps, err)
		}
	})
	t.Run("terminal run", func(t *testing.T) {
		eng := newEngine(t)
		ag := &cdt918SteerAgent{actionsAgent: &actionsAgent{}}
		c := cdt918SteerChief(t, eng, ag)
		const runID = "CDT-918-TERMINAL"
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
		st := stateOfRun(t, eng, runID)
		if err := run.New(eng, runID).Complete(context.Background(), st.Owner, st.Token, nil, nil); err != nil {
			t.Fatal(err)
		}
		if steps, err := c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
			t.Fatalf("steps = %+v, %v; want no action on a terminal run", steps, err)
		}
	})
}

// AC3: a first attempt with a spawned pid but no session gets a fresh Retry,
// carrying the claim premise; the newer running attempt suppresses questions.
func TestCDT918HandshakeFreshRetryCarriesClaimPremise(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	c := newActionsChief(t, eng, base)
	const runID = "CDT-918-HS"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "")
	cdt918Halt(t, eng, runID, run.ReasonHandshakeFailed)
	cdt957PastHandshakeBackoff(t, c, runID)

	steps, err := c.ScanHandshakes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "retried" {
		t.Fatalf("first pass = %+v, want one fresh retry", steps)
	}
	calls := base.recorded()
	if len(calls) != 1 || calls[0].RunID != runID+"-r2" || calls[0].Request.Premise != cdt918Premise {
		t.Fatalf("retry calls = %+v, want %s-r2 with the exact claim premise", calls, runID)
	}
	if steps, err = c.ScanHandshakes(context.Background()); err != nil || len(steps) != 0 {
		t.Fatalf("re-tick while retry runs = %+v, %v; want no question", steps, err)
	}
	restarted := newActionsChief(t, eng, base)
	restarted.started = c.started
	if steps, err = restarted.ScanHandshakes(context.Background()); err != nil || len(steps) != 0 {
		t.Fatalf("same-boot restart = %+v, %v; want no duplicate retry or question", steps, err)
	}
}

// AC3 (amended by SPEC-080 CDT-962 AC3): a session-less attempt — a non-first
// attempt or a spawn-without-pid run — takes the fresh Retry path and starts
// the next -rN attempt; the old immediate-question arm is gone.
func TestCDT918HandshakeUnavailableRetryAsksForRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		runID    string
		ticket   string
		pid      bool
		wantNext string
	}{
		{name: "non-first attempt", runID: "CDT-918-HS-r2", ticket: "CDT-918-HS",
			pid: true, wantNext: "CDT-918-HS-r3"},
		{name: "spawn without pid", runID: "CDT-918-HS", ticket: "CDT-918-HS",
			pid: false, wantNext: "CDT-918-HS-r2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			base := &actionsAgent{}
			c := newActionsChief(t, eng, base)
			if tc.pid {
				cdt918SeedRunning(t, eng, tc.runID, tc.ticket, cdt918Premise, "")
			} else {
				cdt918SeedWithoutPID(t, eng, tc.runID, tc.ticket)
			}
			cdt918Halt(t, eng, tc.runID, run.ReasonHandshakeFailed)
			cdt957PastHandshakeBackoff(t, c, tc.runID)
			steps, err := c.ScanHandshakes(context.Background())
			if err != nil || len(steps) != 1 || steps[0].Step != stepRetry ||
				steps[0].Outcome != "retried" {
				t.Fatalf("steps = %+v, %v; want one fresh retry", steps, err)
			}
			calls := base.recorded()
			if len(calls) != 1 || calls[0].RunID != tc.wantNext {
				t.Errorf("retry calls = %+v, want the fresh %s attempt", calls, tc.wantNext)
			}
		})
	}
}

// CDT-918 AC3: a spent fresh-retry allowance asks the operator to retry.
func TestCDT918HandshakeSpentFreshRetryAsksForRetry(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	c := newActionsChief(t, eng, base)
	const runID = "CDT-918-HS-SPENT"
	c.handshakeBootAllowance = 1
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "")
	cdt918Halt(t, eng, runID, run.ReasonHandshakeFailed)
	st := stateOfRun(t, eng, runID)
	episode := bootEpisode(c.bootStamp(), st.Halt.Seq)
	if _, err := c.journalRecoveryStep(context.Background(), runID, RecoveryStepRequest{
		Ladder: LadderHandshakeFailed, Step: stepRetry, Episode: episode, Outcome: "retried",
	}); err != nil {
		t.Fatal(err)
	}
	cdt957PastHandshakeBackoff(t, c, runID)
	steps, err := c.ScanHandshakes(context.Background())
	if err != nil || len(steps) != 1 || steps[0].Step != stepQuestion ||
		!strings.Contains(steps[0].Reason, "retry") {
		t.Fatalf("steps = %+v, %v; want a question naming retry after the spent allowance", steps, err)
	}
	if len(base.recorded()) != 0 {
		t.Errorf("spawned %d runs, want none after the spent allowance", len(base.recorded()))
	}
}

// AC2's host negative arm applies to a halted premise_undelivered run too:
// hosts without a turn-begin witness keep their shipped resume path.
func TestCDT918PremiseLadderSkipsHostWithoutTurnBeginWitness(t *testing.T) {
	for _, halted := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "halted"}[halted], func(t *testing.T) {
			eng := newEngine(t)
			base := &actionsAgent{}
			ag := &cdt918SteerAgent{actionsAgent: base}
			c := cdt918SteerChief(t, eng, ag)
			const runID = "CDT-918-NO-WITNESS"
			cdt918SeedRunningOnHost(t, eng, runID, runID, cdt918Premise, "sess-918", "claude")
			if halted {
				cdt918Halt(t, eng, runID, run.ReasonPremiseUndelivered)
			} else {
				at := time.Now().UTC()
				c.Now = func() time.Time { return at }
				at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)
			}
			steps, err := c.ScanPremiseUndelivered(context.Background())
			if err != nil || len(steps) != 0 {
				t.Fatalf("steps = %+v, %v; want no resend", steps, err)
			}
			if len(base.recorded()) != 0 || len(ag.recordedFrames()) != 0 {
				t.Fatalf("host without a witness received an automatic action")
			}
		})
	}
}

// AC2 also suppresses a resend when the live capture already has a turn-begin
// witness after session capture, even before the premise row closes.
func TestCDT918PremiseLadderSkipsLiveTurnBeginWitness(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	ag := &cdt918SteerAgent{actionsAgent: base}
	c := cdt918SteerChief(t, eng, ag)
	const runID = "CDT-918-LIVE-WITNESS"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
	at := time.Now().UTC()
	c.Now = func() time.Time { return at }
	at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)
	cap := hostadapter.NewCapture(hostadapter.HostGrok)
	_, err := cap.Write([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-918","update":{"sessionUpdate":"session_info_update"}}}` + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	c.runs[runID] = &runRecord{Host: hostadapter.HostGrok, Cap: cap}
	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil || len(steps) != 0 {
		t.Fatalf("steps = %+v, %v; want no resend after a turn began", steps, err)
	}
	if len(ag.recordedFrames()) != 0 {
		t.Fatalf("steer frames = %v, want none after a turn began", ag.recordedFrames())
	}
}

// AC3's first-attempt test is the plain ticket slug, even when that slug itself
// ends in an attempt-looking suffix.
func TestCDT918HandshakeFirstAttemptUsesPlainTicketSlug(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	c := newActionsChief(t, eng, base)
	const ticket = "CDT-918-r2"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "")
	cdt918Halt(t, eng, ticket, run.ReasonHandshakeFailed)
	cdt957PastHandshakeBackoff(t, c, ticket)
	steps, err := c.ScanHandshakes(context.Background())
	if err != nil || len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "retried" {
		t.Fatalf("steps = %+v, %v; want a fresh first-attempt retry", steps, err)
	}
	calls := base.recorded()
	if len(calls) != 1 || calls[0].RunID != ticket+"-r2" || calls[0].Request.Premise != cdt918Premise {
		t.Fatalf("retry calls = %+v, want %s-r2 with the exact claim premise", calls, ticket)
	}
}

func TestCDT918DetailFoldKeepsPremiseRowText(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-918-ROW-TEXT"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
	seedPremisePair(t, eng, runID, "the row's exact premise", map[string]any{
		"delivered": true, "attempt": 1,
	})
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	_, premise, _ := detailFold(events)
	if premise != "the row's exact premise" {
		t.Fatalf("detail premise = %q, want the closed row's text", premise)
	}
}

// CDT-918 AC1: an empty premise row suppresses the durable claim fallback.
func TestCDT918DetailFoldDoesNotFallbackWhenPremiseRowIsEmpty(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-918-EMPTY-ROW"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
	appendSeededEffect(t, eng, runID, agent.EffectPremise,
		map[string]any{"premise": ""}, "agent:premise:"+runID+"#1")
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	_, premise, _ := detailFold(events)
	if premise != "" {
		t.Fatalf("detail premise = %q, want the empty premise row to suppress the claim fallback", premise)
	}
}

// AC2: a refused automatic resend is journaled once, and the next tick asks
// the operator instead of retrying the refused action.
func TestCDT918PremiseLadderRefusedResendAsksNextTick(t *testing.T) {
	t.Run("correct", func(t *testing.T) {
		eng := newEngine(t)
		ag := &cdt918SteerAgent{actionsAgent: &actionsAgent{}, err: errors.New("steer refused")}
		c := cdt918SteerChief(t, eng, ag)
		const runID = "CDT-918-REFUSED-CORRECT"
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
		at := time.Now().UTC()
		c.Now = func() time.Time { return at }
		at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)

		steps, err := c.ScanPremiseUndelivered(context.Background())
		if err != nil || len(steps) != 1 || steps[0].Step != stepPremiseResend ||
			steps[0].Outcome != "refused" {
			t.Fatalf("first pass = %+v, %v; want one refused resend", steps, err)
		}
		steps, err = c.ScanPremiseUndelivered(context.Background())
		if err != nil || len(steps) != 1 || steps[0].Step != stepQuestion {
			t.Fatalf("next tick = %+v, %v; want the operator question", steps, err)
		}
		if len(ag.recordedFrames()) != 1 {
			t.Fatalf("steer attempts = %d, want one refused attempt", len(ag.recordedFrames()))
		}
	})

	t.Run("resume", func(t *testing.T) {
		eng := newEngine(t)
		const runID = "CDT-918-REFUSED-RESUME"
		base := &actionsAgent{errs: map[string]error{runID: errors.New("resume refused")}}
		c := newActionsChief(t, eng, base)
		cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
		cdt918Halt(t, eng, runID, run.ReasonPremiseUndelivered)

		steps, err := c.ScanPremiseUndelivered(context.Background())
		if err != nil || len(steps) != 1 || steps[0].Step != stepPremiseResend ||
			steps[0].Outcome != "refused" {
			t.Fatalf("first pass = %+v, %v; want one refused resume", steps, err)
		}
		steps, err = c.ScanPremiseUndelivered(context.Background())
		if err != nil || len(steps) != 1 || steps[0].Step != stepQuestion {
			t.Fatalf("next tick = %+v, %v; want the operator question", steps, err)
		}
		if len(base.recorded()) != 1 {
			t.Fatalf("resume attempts = %d, want one refused attempt", len(base.recorded()))
		}
	})
}

// AC2: a halted run with no journaled premise asks for that premise instead of
// inventing text or taking the resume path.
func TestCDT918HaltedMissingPremiseAsksForMissingPremise(t *testing.T) {
	eng := newEngine(t)
	base := &actionsAgent{}
	c := newActionsChief(t, eng, base)
	const runID = "CDT-918-HALTED-NO-PREMISE"
	cdt918SeedRunning(t, eng, runID, runID, "", "sess-918")
	cdt918Halt(t, eng, runID, run.ReasonPremiseUndelivered)

	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil || len(steps) != 1 || steps[0].Step != stepQuestion ||
		!strings.Contains(steps[0].Detail, "missing premise") {
		t.Fatalf("steps = %+v, %v; want a missing-premise question", steps, err)
	}
	if len(base.recorded()) != 0 {
		t.Fatalf("resume calls = %d, want none without a premise", len(base.recorded()))
	}
}

// AC2: durable progress moves the question bound, but never opens a second
// automatic resend in the same captured-session episode.
func TestCDT918PremiseLadderDurableProgressDoesNotResendAgain(t *testing.T) {
	eng := newEngine(t)
	ag := &cdt918SteerAgent{actionsAgent: &actionsAgent{}}
	c := cdt918SteerChief(t, eng, ag)
	const runID = "CDT-918-PROGRESS-BOUND"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-918")
	at := time.Now().UTC()
	c.Now = func() time.Time { return at }
	at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)

	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil || len(steps) != 1 || steps[0].Step != stepPremiseResend {
		t.Fatalf("first pass = %+v, %v; want one resend", steps, err)
	}
	st := stateOfRun(t, eng, runID)
	progressAt := at.Add(time.Second)
	m := run.New(eng, runID)
	m.Now = func() time.Time { return progressAt }
	if err := m.Progress(context.Background(), st.Owner, st.Token, journal.FormatTS(progressAt)); err != nil {
		t.Fatalf("progress: %v", err)
	}

	c = cdt918SteerChief(t, eng, ag)
	at = progressAt
	c.Now = func() time.Time { return at }
	if steps, err = c.ScanPremiseUndelivered(context.Background()); err != nil || len(steps) != 0 {
		t.Fatalf("progress pass = %+v, %v; want the question bound to move", steps, err)
	}
	if len(ag.recordedFrames()) != 1 {
		t.Fatalf("steer count = %d, want no second resend", len(ag.recordedFrames()))
	}

	at = at.Add(agent.DefaultPremiseTurnBeginWait + time.Second)
	steps, err = c.ScanPremiseUndelivered(context.Background())
	if err != nil || len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("progress bound pass = %+v, %v; want one question", steps, err)
	}
	if len(ag.recordedFrames()) != 1 {
		t.Fatalf("steer count = %d, want the original resend only", len(ag.recordedFrames()))
	}
}
