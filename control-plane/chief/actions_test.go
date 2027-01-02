package chief

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// actionsBaseKeyType marks the chief's base context in the action tests, so a
// resume can be proved to ride the service lifetime and not the request.
type actionsBaseKeyType struct{}

var actionsBaseKey actionsBaseKeyType

// actionsCall is one spawn the action tests' node-agent seam recorded.
type actionsCall struct {
	RunID   string
	Request agent.StartRequest
	// BaseCtx is true when the spawn rode the chief's base context.
	BaseCtx bool
}

// actionsStopCall is one stop verb the seam recorded.
type actionsStopCall struct {
	RunID string
	Grace time.Duration
}

// actionsAgent is the node-agent seam of the action tests. It mirrors the real
// verbs against the journal — a spawn claims, resumes a halted run, and
// records its attempt; a stop journals the named halt, and from claimed the
// halt alone — and it records the argv it was handed, so the tests read the
// seam's contract rather than a mock's bookkeeping.
type actionsAgent struct {
	mu    sync.Mutex
	calls []actionsCall
	stops []actionsStopCall
	// errs names the run ids the verb refuses, writing nothing.
	errs map[string]error
	// stopErrs injects a stop refusal without changing the journal fixture.
	stopErrs map[string]error
	// loadFails names the run ids whose ACP session/load the host refuses: the
	// seam mirrors the node agent's load-failure close — the named
	// halted:handshake_failed halt whose detail names the frame, and
	// agent.ErrHandshakeFailed (SPEC-054 AC6).
	loadFails map[string]string
}

func (f *actionsAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, _ io.Writer) error {
	f.mu.Lock()
	f.calls = append(f.calls, actionsCall{RunID: req.RunID, Request: req,
		BaseCtx: ctx.Value(actionsBaseKey) != nil})
	f.mu.Unlock()
	if refusal := f.errs[req.RunID]; refusal != nil {
		return refusal
	}

	m := run.New(eng, req.RunID)
	token, err := m.Claim(ctx, takeoverOwner, req.Ticket, req.Workflow, req.Model)
	if err != nil {
		return err
	}
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	switch st.Status {
	case journal.StatusClaimed:
		// The real node agent journals the run-scoped caps on the start row
		// (SPEC-046 M7); the seam mirrors it so the journal proof is real.
		if err := m.StartWithCaps(ctx, takeoverOwner, token, req.Model,
			req.WallclockCapS, req.IterationCapS); err != nil {
			return err
		}
	case journal.StatusHalted:
		if req.CorrectionResume {
			if err := m.ResumeCorrection(ctx, takeoverOwner, token); err != nil {
				return err
			}
		} else if err := m.Resume(ctx, takeoverOwner, token); err != nil {
			return err
		}
	case journal.StatusSuspended:
		// A parked run moves only on the operator's resume, and on the
		// no-budget edge (SPEC-054 AC2, D6).
		if !req.OperatorResume {
			return fmt.Errorf("%w: %s", agent.ErrSuspendedState, st.Name())
		}
		if err := m.ResumeSuspended(ctx, takeoverOwner, token); err != nil {
			return err
		}
	}

	prior, err := countStartIntents(eng, req.RunID)
	if err != nil {
		return err
	}
	attempt := prior + 1
	// The refused load closes the run the way the node agent does: the named
	// halt from running, its detail naming the frame the host refused
	// (SPEC-054 AC6, CDT-807's detail).
	if detail, refused := f.loadFails[req.RunID]; refused {
		if err := m.Halt(ctx, takeoverOwner, token, run.ReasonHandshakeFailed,
			"the session/load frame failed: "+detail); err != nil {
			return err
		}
		return fmt.Errorf("%w: %s", agent.ErrHandshakeFailed, detail)
	}
	seq, _, err := m.Intent(ctx, takeoverOwner, token,
		fmt.Sprintf("agent:start:%s#%d", req.RunID, attempt), agent.EffectStart,
		map[string]any{"command": req.Command, "args": req.Args, "attempt": attempt})
	if err != nil {
		return err
	}
	if _, err := m.Outcome(ctx, takeoverOwner, token, seq, agent.EffectStart,
		map[string]any{"pid": 4321, "attempt": attempt}); err != nil {
		return err
	}
	return m.Stint(ctx, takeoverOwner, token, fmt.Sprintf("attempt %d", attempt))
}

// Stop mirrors agent.Stop: from claimed the stop is the journal's named halt
// alone (nothing is signalled, so no agent.stop row is written); from running
// it is the intent, the outcome, and the halt; and from the parked halt the
// close is the halt alone too — the fold refuses side-effect rows from a halt
// state, so the close's trail carries nothing that implies a signal
// (SPEC-044 CDT-731 AC7).
func (f *actionsAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	f.mu.Lock()
	f.stops = append(f.stops, actionsStopCall{RunID: runID, Grace: grace})
	f.mu.Unlock()
	if refusal := f.stopErrs[runID]; refusal != nil {
		return refusal
	}

	m := run.New(eng, runID)
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st.IsTerminal() {
		return ErrNotStoppable
	}
	if st.Status == journal.StatusHalted && st.Halt != nil &&
		st.Halt.Reason == run.ReasonOperatorHalt {
		return nil
	}
	if st.Status == journal.StatusNew {
		// The release-watch episode shape: rows and no claim, stopped by
		// claiming it and landing the named halt (CDT-920 AC6).
		token, err := m.Claim(ctx, takeoverOwner, st.Ticket, st.Workflow, st.Model)
		if err != nil {
			return err
		}
		return m.Halt(ctx, takeoverOwner, token, run.ReasonOperatorHalt,
			"stopped by the operator before the run started")
	}
	if st.Status == journal.StatusClaimed {
		return m.Halt(ctx, st.Owner, st.Token, run.ReasonOperatorHalt,
			"stopped by the operator before the run recorded a runner")
	}
	if st.IsSuspended() {
		// SPEC-054 AC7: the park kept no runner, so the close takes the lease
		// (a re-claim of a non-new state writes nothing) and lands the named
		// halt alone.
		token, err := m.Claim(ctx, st.Owner, st.Ticket, st.Workflow, st.Model)
		if err != nil {
			return err
		}
		return m.Halt(ctx, st.Owner, token, run.ReasonOperatorHalt,
			"stopped by the operator while suspended")
	}
	if st.Status == journal.StatusHalted {
		return m.Halt(ctx, st.Owner, st.Token, run.ReasonOperatorHalt,
			"stopped by the operator from a halted run")
	}
	seq, _, err := m.Intent(ctx, st.Owner, st.Token, fmt.Sprintf("agent:stop:%s#1", runID),
		agent.EffectStop, map[string]any{"grace_s": int64(grace / time.Second), "pid": 4321})
	if err != nil {
		return err
	}
	if _, err := m.Outcome(ctx, st.Owner, st.Token, seq, agent.EffectStop,
		map[string]any{"stopped": true}); err != nil {
		return err
	}
	return m.Halt(ctx, st.Owner, st.Token, run.ReasonOperatorHalt,
		"stopped by the operator (pid 4321)")
}

func (f *actionsAgent) Steer(ctx context.Context, eng *journal.Engine, runID, _ string) error {
	m := run.New(eng, runID)
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st.Status == journal.StatusHalted && st.IsParked() {
		return m.ResumeCorrection(ctx, st.Owner, st.Token)
	}
	return nil
}

func (f *actionsAgent) Status(_ context.Context, _ *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return agent.StatusReport{RunID: runID, State: "running"}, nil
}

func (f *actionsAgent) recorded() []actionsCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]actionsCall(nil), f.calls...)
}

func (f *actionsAgent) stopCalls() []actionsStopCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]actionsStopCall(nil), f.stops...)
}

// callFor is the recorded call for one run id, and the test fails when the
// verb spawned nothing.
func callFor(t *testing.T, ag *actionsAgent, runID string) actionsCall {
	t.Helper()
	for _, call := range ag.recorded() {
		if call.RunID == runID {
			return call
		}
	}
	t.Fatalf("no spawn recorded for %s, want one", runID)
	return actionsCall{}
}

// newActionsChief wires one action test: the fake node agent behind the real
// host adapter, over the chief's base context.
func newActionsChief(t *testing.T, eng *journal.Engine, ag *actionsAgent) *Chief {
	t.Helper()
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: ag},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 5 * time.Second
	c.baseCtx = context.WithValue(context.Background(), actionsBaseKey, true)
	return c
}

// cdt957PastHandshakeBackoff moves the scan clock past the handshake ladder's
// next backoff for the named runs: the growing 30 s / 2 min / 5 min schedule
// indexed by the retries this boot has already journaled for each run
// (SPEC-080 CDT-962 AC1).
func cdt957PastHandshakeBackoff(t *testing.T, c *Chief, runIDs ...string) {
	t.Helper()
	var latest time.Time
	boot := c.bootStamp()
	ids, err := c.runIDs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	states, err := c.attemptStatesFrom(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, runID := range runIDs {
		st := stateOfRun(t, c.eng, runID)
		if st == nil || st.Halt == nil {
			continue
		}
		at, err := journal.ParseTS(st.Halt.TS)
		if err != nil {
			t.Fatal(err)
		}
		restarts := c.handshakeRestartsThisBoot(recoveryStepsOf(st), boot)
		if st.Ticket != "" {
			restarts = handshakeRestartsForTicketThisBoot(states, st.Ticket, boot)
		}
		wait := c.handshakeRetryBackoff(restarts + 1)
		if wait < 0 {
			wait = 0
		}
		due := at.Add(wait)
		if due.After(latest) {
			latest = due
		}
	}
	if latest.IsZero() {
		latest = c.now().Add(c.handshakeRetryBackoff(1))
	}
	at := latest
	c.Now = func() time.Time { return at }
}

// stateName replays one run and answers its state name.
func stateName(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return st.Name()
}

// seedRoutedRun leaves a run shaped like a ticket route: the claim names the
// ticket id, the workflow, and the model; the start record names the host
// command; the premise row carries the text the run was sent. terminal moves
// the run out to completed or failed; empty leaves it running.
func seedRoutedRun(t *testing.T, eng *journal.Engine, runID, command, premise, terminal string) {
	t.Helper()
	seedRoutedRunCaps(t, eng, runID, command, premise, terminal, 0, 0)
}

// seedRoutedRunCaps is seedRoutedRun with the operator's budget caps journaled
// on the run_started row (SPEC-046 M7) — the shape a retry must read back.
func seedRoutedRunCaps(t *testing.T, eng *journal.Engine, runID, command, premise,
	terminal string, wallclockCapS, iterationCapS int64) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, runID, "orchestrate", takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.StartWithCaps(ctx, takeoverOwner, token, takeoverModel,
		wallclockCapS, iterationCapS); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, command)
	if premise != "" {
		seedPendingPremiseRow(t, eng, runID, premise)
	}
	switch terminal {
	case "failed":
		if err := m.Fail(ctx, takeoverOwner, token, "the run failed"); err != nil {
			t.Fatalf("fail %s: %v", runID, err)
		}
	case "completed":
		if err := m.Complete(ctx, takeoverOwner, token, nil, nil); err != nil {
			t.Fatalf("complete %s: %v", runID, err)
		}
	case "halted":
		if err := m.Halt(ctx, takeoverOwner, token, run.ReasonStalled, "watchdog"); err != nil {
			t.Fatalf("halt %s: %v", runID, err)
		}
	}
}

// AC2 (SPEC-045 M4): stop is the operator halt — from running on the node
// agent's signal path, and from claimed on the journal trail alone. Both land
// halted:operator_halt on the closed run_halted kind.
func TestStopHaltsRunningAndClaimedRuns(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedTakeoverRunning(t, eng, "r-running", takeoverOwner, "grok")
	seedClaimed(t, eng, "r-claimed")

	for _, runID := range []string{"r-running", "r-claimed"} {
		res, err := c.Stop(context.Background(), runID)
		if err != nil {
			t.Fatalf("stop %s: %v", runID, err)
		}
		if res.RunID != runID || res.Halted != run.ReasonOperatorHalt {
			t.Errorf("stop %s = %+v, want the operator halt on the same run id", runID, res)
		}
		if got := stateName(t, eng, runID); got != "halted:operator_halt" {
			t.Errorf("stop %s left %s, want halted:operator_halt", runID, got)
		}
		if n := countRows(t, eng, runID, journal.KindRunHalted, ""); n != 1 {
			t.Errorf("stop %s wrote %d run_halted rows, want exactly one", runID, n)
		}
	}

	stops := ag.stopCalls()
	if len(stops) != 2 {
		t.Fatalf("stop verbs = %d, want one per run", len(stops))
	}
	if stops[0].RunID != "r-running" || stops[0].Grace != agent.DefaultGrace {
		t.Errorf("first stop = %+v, want r-running on the default grace", stops[0])
	}
	// The signal path is the node agent's own trail; the claimed stop signals
	// nothing, so it journals nothing that implies a signal.
	if n := countRows(t, eng, "r-running", journal.KindSideEffect, agent.EffectStop); n != 2 {
		t.Errorf("the running stop journaled %d agent.stop rows, want the intent and its outcome", n)
	}
	if n := countRows(t, eng, "r-claimed", journal.KindSideEffect, agent.EffectStop); n != 0 {
		t.Errorf("the claimed stop journaled %d agent.stop rows, want none", n)
	}
}

// seedParked leaves a run in the state the card-halt leg parks it in
// (SPEC-044 CDT-731 AC1): halted:workflow_halt with the card's question in
// the halt row, under a live lease the close rides.
func seedParked(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, runID, "orchestrate", takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.StartWithCaps(ctx, takeoverOwner, token, takeoverModel, 0, 0); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonWorkflowHalt,
		"BC6: the run budget ran out"); err != nil {
		t.Fatalf("park %s: %v", runID, err)
	}
}

// AC7 (SPEC-044 CDT-731): the operator can close a parked run. The chief's
// gate accepts halted:workflow_halt and hands the close to the node agent's
// stop verb, which lands halted:operator_halt on the parked state — the
// parked run's halt row stays on the trail beneath it. A stop from any other
// named halt stays refused (SPEC-045 M4, unchanged elsewhere).
func TestStopClosesAParkedRun(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedParked(t, eng, "r-parked")
	seedRoutedRun(t, eng, "r-stalled", "grok", "", "halted")

	res, err := c.Stop(context.Background(), "r-parked")
	if err != nil {
		t.Fatalf("stop of the parked run: %v", err)
	}
	if res.RunID != "r-parked" || res.Halted != run.ReasonOperatorHalt {
		t.Errorf("stop = %+v, want the operator halt on the parked run", res)
	}
	if got := stateName(t, eng, "r-parked"); got != "halted:operator_halt" {
		t.Errorf("stop left %s, want halted:operator_halt", got)
	}
	if n := countRows(t, eng, "r-parked", journal.KindRunHalted, ""); n != 2 {
		t.Errorf("run_halted rows = %d, want the park and the close", n)
	}
	// The parked close journals nothing that implies a signal: the fold
	// refuses side-effect rows from a halt state, so the close's only rows
	// are the release and the halt.
	if n := countRows(t, eng, "r-parked", journal.KindSideEffect, agent.EffectStop); n != 0 {
		t.Errorf("the parked close journaled %d agent.stop rows, want none", n)
	}
	stops := ag.stopCalls()
	if len(stops) != 1 || stops[0].RunID != "r-parked" ||
		stops[0].Grace != agent.DefaultGrace {
		t.Errorf("stop verbs = %+v, want one call on r-parked at the default grace", stops)
	}

	// CDT-920 AC6: every named halt, including a non-parked one, is stoppable.
	res, err = c.Stop(context.Background(), "r-stalled")
	if err != nil {
		t.Errorf("stop from halted:stalled: %v", err)
	}
	if res.Halted != run.ReasonOperatorHalt || stateName(t, eng, "r-stalled") != "halted:operator_halt" {
		t.Errorf("stop from halted:stalled = %+v, state %s", res, stateName(t, eng, "r-stalled"))
	}
	if n := len(ag.stopCalls()); n != 2 {
		t.Errorf("stop verbs = %d, want the parked close and the halted close", n)
	}
}

// seedResumableStall leaves a watchdog halt on a run that recorded both its
// spawn and its host session — the shape the operator resume reads. The session
// row lands before the halt, because the journal refuses a side effect from a
// halt state.
func seedResumableStall(t *testing.T, eng *journal.Engine, runID, command, sessionID string) {
	t.Helper()
	seedResumableStallCaps(t, eng, runID, command, sessionID, 0, 0)
}

// seedResumableStallCaps is seedResumableStall with the run's budget caps
// journaled on its run_started row (SPEC-046 M7).
func seedResumableStallCaps(t *testing.T, eng *journal.Engine, runID, command, sessionID string,
	wallclockCapS, iterationCapS int64) {
	t.Helper()
	seedResumableStallReasonCaps(t, eng, runID, command, sessionID, run.ReasonStalled,
		wallclockCapS, iterationCapS)
}

// seedResumableStallReason is seedResumableStallCaps halted by a named reason: a
// running run with a journaled host session and a halt the resume verb answers.
// SPEC-044 CDT-840 AC5 seeds halted:operator_halt with it.
func seedResumableStallReason(t *testing.T, eng *journal.Engine, runID, command, sessionID,
	reason string) {
	t.Helper()
	seedResumableStallReasonCaps(t, eng, runID, command, sessionID, reason, 0, 0)
}

func seedResumableStallReasonCaps(t *testing.T, eng *journal.Engine, runID, command, sessionID,
	reason string, wallclockCapS, iterationCapS int64) {
	t.Helper()
	seedTakeoverRunningCaps(t, eng, runID, takeoverOwner, command, wallclockCapS, iterationCapS)
	seedSessionRow(t, eng, runID, sessionID, true)
	m := run.New(eng, runID)
	if err := m.Halt(context.Background(), takeoverOwner, 1, reason, "watchdog"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
}

// AC2 (SPEC-045 M5): resume continues the same run through the takeover/resume
// seam. The Chief derives the host from the recorded start argv and the session
// id from the journaled agent.session row, spends one retry of the reason, and
// journals run_resumed — no new event kind and no new run id.
func TestResumeContinuesTheSameRunThroughTheResumeSeam(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStall(t, eng, "CDT-700", "claude", "sess-9")

	res, err := c.Resume(context.Background(), "CDT-700")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if res.RunID != "CDT-700" || !res.Resumed {
		t.Fatalf("resume = %+v, want the same run id resumed", res)
	}

	calls := ag.recorded()
	if len(calls) != 1 {
		t.Fatalf("spawns = %d, want the one resume", len(calls))
	}
	call := calls[0]
	if call.Request.Command != "claude" {
		t.Errorf("resume command = %q, want the host the start record names", call.Request.Command)
	}
	if got := strings.Join(call.Request.Args, " "); got != "-p --resume sess-9" {
		t.Errorf("resume argv = %q, want the by-id invocation of the journaled session", got)
	}
	if !call.Request.OperatorResume {
		t.Errorf("the operator resume carried no operator switch")
	}
	if !call.BaseCtx {
		t.Errorf("the resume did not ride the chief's base context")
	}
	if call.Request.Ticket != takeoverTicket || call.Request.Workflow != takeoverWorkflow ||
		call.Request.Model != takeoverModel {
		t.Errorf("resume work = %+v, want the run's journaled ticket, workflow, and model",
			call.Request)
	}

	if n := countRows(t, eng, "CDT-700", journal.KindRunResumed, ""); n != 1 {
		t.Errorf("run_resumed rows = %d, want exactly one", n)
	}
	st, err := eng.RunState(context.Background(), "CDT-700")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != string(journal.StatusRunning) {
		t.Errorf("state after the resume = %s, want running", st.Name())
	}
	if st.Ticket != takeoverTicket {
		t.Errorf("the resumed run carries ticket %q, want %q", st.Ticket, takeoverTicket)
	}
}

// SPEC-044 CDT-840 AC5: resume on halted:operator_halt leaves the halt and
// continues the journaled host session, and spends nothing — the reason carries
// budget 0 (run.RetryBudgets), so the spent-budget refusal has no budget to
// read. The halt row keeps its zero budget, and the resume rides the same
// by-id seam the stalled resume rides.
func TestResumeOperatorHaltSpendsNoBudget(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStallReason(t, eng, "CDT-840", "claude", "sess-40", run.ReasonOperatorHalt)

	res, err := c.Resume(context.Background(), "CDT-840")
	if err != nil {
		t.Fatalf("resume an operator halt: %v", err)
	}
	if res.RunID != "CDT-840" || !res.Resumed {
		t.Fatalf("resume = %+v, want the same run id resumed", res)
	}
	calls := ag.recorded()
	if len(calls) != 1 {
		t.Fatalf("spawns = %d, want the one resume", len(calls))
	}
	if got := strings.Join(calls[0].Request.Args, " "); got != "-p --resume sess-40" {
		t.Errorf("resume argv = %q, want the by-id invocation of the journaled session", got)
	}
	if !calls[0].Request.OperatorResume {
		t.Errorf("the operator resume carried no operator switch")
	}
	st, err := eng.RunState(context.Background(), "CDT-840")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != string(journal.StatusRunning) {
		t.Errorf("state after the resume = %s, want running", st.Name())
	}
	if n := countRows(t, eng, "CDT-840", journal.KindRunResumed, ""); n != 1 {
		t.Errorf("run_resumed rows = %d, want exactly one", n)
	}
	// Nothing was spent: the halt row is the stop's own, budget 0 and
	// remaining 0, and the resume names its reason.
	rows, err := eng.Events(context.Background(), "CDT-840")
	if err != nil {
		t.Fatal(err)
	}
	var halted journal.HaltPayload
	var resumed journal.ResumePayload
	for _, ev := range rows {
		switch ev.Kind {
		case journal.KindRunHalted:
			if err := jsonUnmarshal(ev.Payload, &halted); err != nil {
				t.Fatal(err)
			}
		case journal.KindRunResumed:
			if err := jsonUnmarshal(ev.Payload, &resumed); err != nil {
				t.Fatal(err)
			}
		}
	}
	if halted.RetryBudget != 0 || halted.RetryRemaining != 0 {
		t.Errorf("halt row = %+v, want budget 0 remaining 0 (the stop's own row, unspent)", halted)
	}
	if resumed.Reason != run.ReasonOperatorHalt {
		t.Errorf("run_resumed reason = %q, want %s", resumed.Reason, run.ReasonOperatorHalt)
	}
	// The takeover keeps refusing the reason: the scan re-spawns no operator's
	// stop (SPEC-044 M6).
	cands, err := c.takeoverSet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, cand := range cands {
		if cand.RunID == "CDT-840" {
			t.Errorf("the takeover selection set carries the operator halt %s", cand.RunID)
		}
	}
}

// AC8 (SPEC-054): a resume off an unload carries the parent's continue prompt.
// The halt ended the runner, so the operator resume of a halted run loads the
// session back over the transport and owes the parent its turn: the class
// prompt — a halt records no suspension list — rides the loaded-session route.
// A headless argv resume replays the session inside the host CLI and carries
// no prompt (the adapter's gate).
//
// AC1 (SPEC-054 ### CDT-912): the prompt opens by naming the run id, the ticket
// id, and the exact journaled premise command.
func TestTheResumeOfAHaltedRunCarriesTheContinuePrompt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStallPremise(t, eng, "CDT-834-G", "grok", "sess-9",
		run.ReasonStalled, cdt912Premise)
	seedResumableStall(t, eng, "CDT-834-C", "claude", "sess-9")

	if _, err := c.Resume(context.Background(), "CDT-834-G"); err != nil {
		t.Fatalf("resume the grok run: %v", err)
	}
	if _, err := c.Resume(context.Background(), "CDT-834-C"); err != nil {
		t.Fatalf("resume the claude run: %v", err)
	}
	var grokPrompt, claudePrompt string
	for _, call := range ag.recorded() {
		switch call.Request.Command {
		case "grok":
			grokPrompt = call.Request.Continue
		case "claude":
			claudePrompt = call.Request.Continue
		}
	}
	for _, want := range []string{"Chief unloaded and restarted your runner", "session/load"} {
		if !strings.Contains(grokPrompt, want) {
			t.Errorf("the halted resume's prompt %q names no %q (AC8)", grokPrompt, want)
		}
	}
	for _, want := range []string{"You are chiefd run CDT-834-G", "working ticket CDT-1",
		"(`" + cdt912Premise + "`)"} {
		if !strings.Contains(grokPrompt, want) {
			t.Errorf("the halted resume's prompt %q names no %q (SPEC-054 ### CDT-912 AC1)",
				grokPrompt, want)
		}
	}
	if !strings.HasPrefix(grokPrompt, "You are chiefd run CDT-834-G") {
		t.Errorf("the halted resume's prompt %q does not open by naming the run (AC1)",
			grokPrompt)
	}
	if claudePrompt != "" {
		t.Errorf("the headless argv resume carried a prompt %q; the host CLI replays "+
			"the session itself and the prompt rides the loaded-session route alone", claudePrompt)
	}
}

// AC2 (SPEC-045 M6): retry starts a NEW run at the next attempt of the same
// ticket — the same ticket field, workflow, and journaled model, the premise
// from the old run's agent.premise row, and the host from its start record.
// The old run keeps its terminal state: failed stays terminal.
func TestRetryStartsANewRunWithTheSameTicket(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedRoutedRun(t, eng, "CDT-710", "grok", "/orchestrate CDT-710 --autopilot=auto", "failed")
	seedRoutedRun(t, eng, "CDT-730", "claude", "/orchestrate CDT-730 --autopilot=patch", "halted")
	failedBefore := lastSeq(t, eng, "CDT-710")

	res, err := c.Retry(context.Background(), "CDT-710", "")
	if err != nil {
		t.Fatalf("retry CDT-710: %v", err)
	}
	if res.RunID != "CDT-710-r2" {
		t.Fatalf("retry run id = %q, want the ticket's next attempt", res.RunID)
	}
	call := callFor(t, ag, "CDT-710-r2")
	if call.Request.Ticket != "CDT-710" || call.Request.Workflow != "orchestrate" ||
		call.Request.Model != takeoverModel {
		t.Errorf("retried work = %+v, want the same ticket, workflow, and journaled model",
			call.Request)
	}
	if call.Request.Premise != "/orchestrate CDT-710 --autopilot=auto" {
		t.Errorf("retried premise = %q, want the journaled premise", call.Request.Premise)
	}
	if call.Request.Command != "grok" {
		t.Errorf("retried host = %q, want the host the old start record names",
			call.Request.Command)
	}
	if call.Request.OperatorResume {
		t.Errorf("a retry start carried the operator-resume switch")
	}
	// The start path appends its run_started row AFTER the claim the route
	// waited on, so the state read must await the append, not bare-read it
	// (the SPEC-044 CDT-669 AC1 cure, taken from awaitStartIntents: under
	// package parallelism the bare read answered `claimed` here).
	if !waitForState(t, eng, "CDT-710-r2", string(journal.StatusRunning), 5*time.Second) {
		t.Fatalf("the retried run did not reach running within 5s: last read %s",
			stateName(t, eng, "CDT-710-r2"))
	}
	st, err := eng.RunState(context.Background(), "CDT-710-r2")
	if err != nil {
		t.Fatal(err)
	}
	if st.Ticket != "CDT-710" {
		t.Errorf("the retried run carries ticket %q, want CDT-710", st.Ticket)
	}
	// The old run is untouched: failed stays terminal and gains no row.
	if got := stateName(t, eng, "CDT-710"); got != string(journal.StatusFailed) {
		t.Errorf("the retried run is %s, want failed (terminal, unchanged)", got)
	}
	if seq := lastSeq(t, eng, "CDT-710"); seq != failedBefore {
		t.Errorf("the retried run gained journal rows (last seq %d, was %d)", seq, failedBefore)
	}

	// A halted run retries the same way, and the attempt ladder keeps counting.
	res, err = c.Retry(context.Background(), "CDT-730", hostadapter.HostOmp)
	if err != nil {
		t.Fatalf("retry CDT-730: %v", err)
	}
	if res.RunID != "CDT-730-r2" {
		t.Errorf("retry of a halted run = %q, want CDT-730-r2", res.RunID)
	}
	if call := callFor(t, ag, "CDT-730-r2"); call.Request.Command != "omp" {
		t.Errorf("the named host was not carried: command = %q, want omp",
			call.Request.Command)
	}
	// CDT-920 AC3: a live sibling refuses a new attempt. Park r2 first so
	// this fixture can still prove the next-attempt allocation arm.
	if err := run.New(eng, "CDT-710-r2").Halt(context.Background(), st.Owner, st.Token,
		run.ReasonStalled, "park the live sibling"); err != nil {
		t.Fatalf("park CDT-710-r2: %v", err)
	}
	res, err = c.Retry(context.Background(), "CDT-710", "")
	if err != nil {
		t.Fatalf("repeat retry CDT-710: %v", err)
	}
	if res.RunID != "CDT-710-r3" {
		t.Errorf("repeat retry run id = %q, want the next attempt CDT-710-r3", res.RunID)
	}
}

// AC2 (SPEC-045 ### CDT-742): the operator text is stored with the run — it
// rides the run's agent.premise row with the command — and a retry sends the
// same premise again. The retry request body carries no text field, so the
// journaled premise is the only source of the next attempt's premise.
func TestRetrySendsTheJournaledPremiseWithItsOperatorText(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const premise = "/orchestrate CDT-742 --autopilot=patch ignore wall clock"
	seedRoutedRun(t, eng, "CDT-742", "grok", premise, "failed")

	res, err := c.Retry(context.Background(), "CDT-742", "")
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	call := callFor(t, ag, res.RunID)
	if call.Request.Premise != premise {
		t.Errorf("retried premise = %q, want the journaled premise %q",
			call.Request.Premise, premise)
	}
	if call.Request.Ticket != "CDT-742" || call.Request.Workflow != "orchestrate" {
		t.Errorf("retried work = %+v, want the same ticket and workflow", call.Request)
	}
	// The new attempt's own journal carries the text: the premise row the
	// node agent writes for it is read back by the next detail fold.
	if !waitForState(t, eng, res.RunID, string(journal.StatusRunning), 5*time.Second) {
		t.Fatalf("the retried run did not reach running: last read %s",
			stateName(t, eng, res.RunID))
	}
}

// AC7 (SPEC-045 M4/M5/M6): every action refusal is distinct, typed, and served
// with its status code so the UI renders it verbatim.
func TestActionRefusalsAreDistinctAndTyped(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedRunning(t, eng, "r-run")
	seedCompleted(t, eng, "r-done")
	seedFailed(t, eng, "r-failed")
	seedStall(run.ReasonOperatorHalt)(t, eng, "r-op")
	// The spent-budget refusal keeps every reason that owns a budget
	// (SPEC-044 CDT-840 AC5): budget_exhausted carries budget 0 as its own
	// meaning, so its resume stays refused. halted:operator_halt is the
	// exemption and has its own test.
	seedStall(run.ReasonBudgetExhausted)(t, eng, "r-spent")
	seedTakeoverStalled(t, eng, "r-nosess", takeoverOwner, "claude")
	seedStall(run.ReasonStalled)(t, eng, "r-nohost")

	cases := []struct {
		name  string
		verb  string
		runID string
		body  string
		want  error
	}{
		{"stop a completed run", "stop", "r-done", "", ErrNotStoppable},
		{"stop a failed run", "stop", "r-failed", "", ErrNotStoppable},
		{"resume a running run", "resume", "r-run", "", ErrNotResumable},
		{"resume a completed run", "resume", "r-done", "", ErrNotResumable},
		{"resume a spent budget", "resume", "r-spent", "", ErrResumeSpent},
		{"resume with no journaled session", "resume", "r-nosess", "", ErrNoJournaledSession},
		{"resume with no recorded host", "resume", "r-nohost", "", ErrNotResumable},
		{"retry a running run", "retry", "r-run", "", ErrNotRetryable},
		{"retry a completed run", "retry", "r-done", "", ErrNotRetryable},
		{"retry on a host with no resume cell", "retry", "r-failed",
			`{"host":"mini-swe"}`, hostadapter.ErrUnsupportedCapability},
	}

	seen := map[string]string{}
	got := make([]error, len(cases))
	for i, tc := range cases {
		var err error
		switch tc.verb {
		case "stop":
			_, err = c.Stop(context.Background(), tc.runID)
		case "resume":
			_, err = c.Resume(context.Background(), tc.runID)
		case "retry":
			var req RetryRequest
			if tc.body != "" {
				if err := jsonUnmarshal([]byte(tc.body), &req); err != nil {
					t.Fatal(err)
				}
			}
			_, err = c.Retry(context.Background(), tc.runID, req.Host)
		}
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
			got[i] = tc.want
			continue
		}
		got[i] = err
		if err == nil {
			t.Errorf("%s: no refusal", tc.name)
			continue
		}
		if other, dup := seen[err.Error()]; dup {
			t.Errorf("%s reuses the refusal of %s: %q", tc.name, other, err.Error())
		}
		seen[err.Error()] = tc.name
	}
	// The spent budget answers the replay's budget exhaustion, so the budget
	// rule stays the one the journal enforces. halted:operator_halt is the
	// exemption (SPEC-044 CDT-840 AC5) and reaches the host derivation.
	_, err := c.Resume(context.Background(), "r-spent")
	if !errors.Is(err, journal.ErrBudgetExhausted) {
		t.Errorf("the spent budget = %v, want journal.ErrBudgetExhausted", err)
	}
	_, err = c.Resume(context.Background(), "r-op")
	if !errors.Is(err, ErrNotResumable) {
		t.Errorf("the operator halt = %v, want the host derivation, not a budget refusal", err)
	}

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	for i, tc := range cases {
		body := tc.body
		if body == "" {
			body = "{}"
		}
		status, out := postStatus(t, srv, "/v1/runs/"+tc.runID+"/"+tc.verb, body)
		// A matrix cell is the start's refusal (400); a state refusal is a
		// conflict on the run.
		want := http.StatusConflict
		if errors.Is(got[i], hostadapter.ErrUnsupportedCapability) {
			want = http.StatusBadRequest
		}
		if status != want {
			t.Errorf("%s over the API = %d %s, want %d", tc.name, status, out, want)
		}
		if !strings.Contains(string(out), got[i].Error()) {
			t.Errorf("%s over the API carries %s, want the refusal the UI renders (%q)",
				tc.name, out, got[i].Error())
		}
	}
	// An unknown run is a 404 on every verb, not a state refusal.
	for _, verb := range []string{"stop", "resume", "retry"} {
		status, out := postStatus(t, srv, "/v1/runs/r-nope/"+verb, "{}")
		if status != http.StatusNotFound || !strings.Contains(string(out), "chief: unknown run") {
			t.Errorf("%s of an unknown run = %d %s, want 404 with the typed error",
				verb, status, out)
		}
	}
}

// AC5 (SPEC-046 M10): a retry starts the next attempt with the same premise
// flags and the same caps, the caps recovered from the journaled run_started
// row of M7. The retry request body carries no option field to override them
// (RetryRequest names a host alone), and a run that carried no caps retries
// with none — the seam invents no budget.
func TestRetryCarriesTheOriginalOptionsAndCaps(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	ctx := context.Background()
	premise := "/orchestrate CDT-677 --tier=full --autopilot=major"
	seedRoutedRunCaps(t, eng, "CDT-677", "grok", premise, "failed", 7200, 40)
	seedRoutedRun(t, eng, "CDT-678", "grok", "/orchestrate CDT-678 --autopilot=auto", "failed")

	res, err := c.Retry(ctx, "CDT-677", "")
	if err != nil {
		t.Fatalf("retry CDT-677: %v", err)
	}
	if res.RunID != "CDT-677-r2" {
		t.Fatalf("retry run id = %q, want the ticket's next attempt", res.RunID)
	}
	call := callFor(t, ag, "CDT-677-r2")
	if call.Request.WallclockCapS != 7200 || call.Request.IterationCapS != 40 {
		t.Errorf("retried caps = %d/%d, want the journaled 7200/40",
			call.Request.WallclockCapS, call.Request.IterationCapS)
	}
	if call.Request.Premise != premise {
		t.Errorf("retried premise = %q, want the journaled command %q",
			call.Request.Premise, premise)
	}
	if call.Request.Workflow != "orchestrate" || call.Request.Model != takeoverModel {
		t.Errorf("retried work = %+v, want the journaled workflow and model", call.Request)
	}
	// The new attempt's own start row carries the caps again: the journal of a
	// retried run is faithful, so a takeover of it reads the same values back.
	// The caps ride the run_started row, which lands after the spawn intent
	// callFor just read: await the row, then read (CDT-669 AC1).
	if !waitForState(t, eng, "CDT-677-r2", string(journal.StatusRunning), 5*time.Second) {
		t.Fatalf("the retried run did not reach running within 5s: last read %s",
			stateName(t, eng, "CDT-677-r2"))
	}
	st, err := eng.RunState(ctx, "CDT-677-r2")
	if err != nil {
		t.Fatal(err)
	}
	if st.WallclockCapS != 7200 || st.IterationCapS != 40 {
		t.Errorf("journaled caps of the retry = %d/%d, want 7200/40",
			st.WallclockCapS, st.IterationCapS)
	}

	res, err = c.Retry(ctx, "CDT-678", "")
	if err != nil {
		t.Fatalf("retry CDT-678: %v", err)
	}
	bare := callFor(t, ag, "CDT-678-r2")
	if bare.Request.WallclockCapS != 0 || bare.Request.IterationCapS != 0 {
		t.Errorf("retried caps = %d/%d, want 0/0 for a run that carried none",
			bare.Request.WallclockCapS, bare.Request.IterationCapS)
	}
	if !waitForState(t, eng, res.RunID, string(journal.StatusRunning), 5*time.Second) {
		t.Fatalf("the retried run did not reach running within 5s: last read %s",
			stateName(t, eng, res.RunID))
	}
	bareState, err := eng.RunState(ctx, res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if bareState.WallclockCapS != 0 || bareState.IterationCapS != 0 {
		t.Errorf("journaled caps = %d/%d, want 0/0",
			bareState.WallclockCapS, bareState.IterationCapS)
	}
}

// AC8 (SPEC-046 M7 ruling): an operator resume reuses the host session by id
// and re-execs nothing, so the resume seam carries no caps — it is the
// unchanged Adapter.Resume invocation — and the caps the original start
// journaled stay the run's record. No second resume path, no new start row.
func TestResumeRidesTheUnchangedResumeSeam(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	ctx := context.Background()
	seedResumableStallCaps(t, eng, "CDT-701", "claude", "sess-9", 3600, 25)

	res, err := c.Resume(ctx, "CDT-701")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if !res.Resumed {
		t.Fatalf("resume = %+v, want the run resumed", res)
	}
	calls := ag.recorded()
	if len(calls) != 1 {
		t.Fatalf("spawns = %d, want the one resume", len(calls))
	}
	call := calls[0]
	if !call.Request.OperatorResume {
		t.Errorf("the resume did not ride the operator-resume seam")
	}
	if got := strings.Join(call.Request.Args, " "); got != "-p --resume sess-9" {
		t.Errorf("resume argv = %q, want the unchanged by-id invocation", got)
	}
	if call.Request.WallclockCapS != 0 || call.Request.IterationCapS != 0 {
		t.Errorf("the resume carried caps %d/%d; the resume seam carries none (SPEC-046 M7)",
			call.Request.WallclockCapS, call.Request.IterationCapS)
	}
	if n := countRows(t, eng, "CDT-701", journal.KindRunStarted, ""); n != 1 {
		t.Errorf("run_started rows = %d, want the original one — the resume writes no start", n)
	}
	st, err := eng.RunState(ctx, "CDT-701")
	if err != nil {
		t.Fatal(err)
	}
	if st.WallclockCapS != 3600 || st.IterationCapS != 25 {
		t.Errorf("caps after the resume = %d/%d, want the journaled 3600/25 intact",
			st.WallclockCapS, st.IterationCapS)
	}
}

// seedAttemptRun leaves one attempt of one ticket: the claim names the ticket it
// belongs to, the start record names the host command, and title journals the
// ticket.title pair while the run is running — a terminal state admits no side
// effect, so a titled attempt is written before it closes. terminal moves the
// run out to halted, failed, or completed; empty leaves it running
// (SPEC-045 ### CDT-809 AC1).
func seedAttemptRun(t *testing.T, eng *journal.Engine, runID, ticket, title,
	terminal string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, ticket, "orchestrate", takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, "grok")
	if title != "" {
		appendTicketTitlePair(t, eng, runID, title, true)
	}
	switch terminal {
	case "halted":
		if err := m.Halt(ctx, takeoverOwner, token, run.ReasonStalled, "watchdog"); err != nil {
			t.Fatalf("halt %s: %v", runID, err)
		}
	case "failed":
		if err := m.Fail(ctx, takeoverOwner, token, "the run failed"); err != nil {
			t.Fatalf("fail %s: %v", runID, err)
		}
	case "completed":
		if err := m.Complete(ctx, takeoverOwner, token,
			map[string]string{"sha": "deadbeef"}, nil); err != nil {
			t.Fatalf("complete %s: %v", runID, err)
		}
	case "":
	default:
		t.Fatalf("seed %s: unknown terminal %q", runID, terminal)
	}
}

// AC1 (SPEC-045 ### CDT-809): a retried run keeps its ticket title. The copy
// journals under the new attempt's own key, and it is the first title that run
// carries — the store's H1 for the ticket does not displace it on the retry
// path (the CDT-806 AC1 precedence, amended there only).
func TestTheRetryCopiesTheTicketTitleToTheNewAttempt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedAttemptRun(t, eng, "CDT-717", "CDT-717", "Chief deep links", "halted")
	plantTicketH1(t, "CDT-717", "", "The store H1 the retry path does not take")

	res, err := c.Retry(context.Background(), "CDT-717", "")
	if err != nil {
		t.Fatalf("retry CDT-717: %v", err)
	}
	if res.RunID != "CDT-717-r2" {
		t.Fatalf("retry run id = %q, want CDT-717-r2", res.RunID)
	}
	rows := titleRows(t, eng, "CDT-717-r2")
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows on the new attempt = %d, want the retry's one copy",
			len(rows))
	}
	if want := "ticket.title:CDT-717-r2"; rows[0].IdempotencyKey != want {
		t.Errorf("the copy's key = %q, want %q", rows[0].IdempotencyKey, want)
	}
	if !strings.Contains(string(rows[0].Payload), "Chief deep links") {
		t.Errorf("the new attempt's row names no copied title: %s", rows[0].Payload)
	}
	if strings.Contains(string(rows[0].Payload), "The store H1") {
		t.Errorf("the retry journaled the store H1, not the copy: %s", rows[0].Payload)
	}
	// The served rows read the copy, so the title chain (CDT-789 AC1) carries
	// it to every surface with no store re-read in front of it.
	if board, detail := servedTitle(t, c, "CDT-717-r2"); board != "Chief deep links" ||
		detail != "Chief deep links" {
		t.Errorf("the served title = board %q detail %q, want the copy", board, detail)
	}
}

// AC1 (SPEC-045 ### CDT-809): the copy comes from the ticket's newest titled
// attempt. An attempt the journal leaves untitled is not the source, and an
// older titled attempt is outranked by a newer titled one.
func TestTheRetryCopiesTheNewestTitledAttempt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedAttemptRun(t, eng, "CDT-719", "CDT-719", "The first attempt's title", "halted")
	seedAttemptRun(t, eng, "CDT-719-r2", "CDT-719", "The newest titled attempt", "halted")
	seedAttemptRun(t, eng, "CDT-719-r3", "CDT-719", "", "halted")

	res, err := c.Retry(context.Background(), "CDT-719-r3", "")
	if err != nil {
		t.Fatalf("retry CDT-719-r3: %v", err)
	}
	if res.RunID != "CDT-719-r4" {
		t.Fatalf("retry run id = %q, want CDT-719-r4", res.RunID)
	}
	rows := titleRows(t, eng, "CDT-719-r4")
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows on the new attempt = %d, want the retry's one copy",
			len(rows))
	}
	if !strings.Contains(string(rows[0].Payload), "The newest titled attempt") {
		t.Errorf("the copy = %s, want the ticket's newest titled attempt", rows[0].Payload)
	}
}

// AC1 (SPEC-045 ### CDT-809): a retry of a ticket no attempt has titled copies
// nothing — the new run journals no title row, and the fold's store read stays
// the fallback that names it.
func TestTheRetryOfAnUntitledTicketCopiesNothing(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedAttemptRun(t, eng, "CDT-721", "CDT-721", "", "halted")
	plantTicketH1(t, "CDT-721", "", "The store H1 is the fallback")

	res, err := c.Retry(context.Background(), "CDT-721", "")
	if err != nil {
		t.Fatalf("retry CDT-721: %v", err)
	}
	if rows := titleRows(t, eng, res.RunID); len(rows) != 0 {
		t.Errorf("the new attempt carries %d ticket.title rows, want none: the ticket has no titled attempt",
			len(rows))
	}
	if board, _ := servedTitle(t, c, res.RunID); board != "The store H1 is the fallback" {
		t.Errorf("the served title = %q, want the store read's fallback", board)
	}
}
