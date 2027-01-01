package chief

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt972AdoptRecorder keeps the node-agent request while the existing fake
// adoption performs its journal road. It proves the resume flags without
// replacing the takeover fixture.
type cdt972AdoptRecorder struct {
	*adoptAgent
	mu       sync.Mutex
	requests []agent.StartRequest
}

func (r *cdt972AdoptRecorder) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	r.mu.Unlock()
	return r.adoptAgent.AdoptSupervise(ctx, eng, req, sessionOut)
}

func (r *cdt972AdoptRecorder) startRequests() []agent.StartRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]agent.StartRequest(nil), r.requests...)
}

func cdt972AdoptionFixture(t *testing.T, runID string) (*Chief, *cdt972AdoptRecorder, *journal.Engine) {
	t.Helper()
	eng := newEngine(t)
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, "sess-972-adopt", true)
	st := stateOfRun(t, eng, runID)
	if err := run.New(eng, runID).Halt(context.Background(), st.Owner, st.Token,
		run.ReasonWorkflowHalt, "CDT-972 parked adoption"); err != nil {
		t.Fatal(err)
	}
	base := &adoptAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	recorder := &cdt972AdoptRecorder{adoptAgent: base}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: recorder},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 5 * time.Second
	c.baseCtx = context.WithValue(context.Background(), takeoverBaseKey, true)
	c.Now = takeoverClock(30 * time.Second)
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: 4242, Owner: eng.Path()},
	})
	return c, recorder, eng
}

// MUST/CDT-972 AC5: a parked halted run with a live adopted shim is selected
// for reattach, not left without a supervision or spawned beside the runner.
func TestCDT972ParkedHaltedTakeoverReusesAdoptedRunner(t *testing.T) {
	const runID = "grok-cdt-972-parked-takeover"
	c, recorder, eng := cdt972AdoptionFixture(t, runID)
	before := startIntents(t, eng, runID)
	report, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(report.Taken); len(got) != 1 || got[0] != runID {
		t.Fatalf("taken = %v, want the parked adopted run", got)
	}
	requests := recorder.startRequests()
	if len(requests) != 1 {
		t.Fatalf("adoption requests = %d, want one reattach", len(requests))
	}
	if !requests[0].OperatorResume || requests[0].CorrectionResume {
		t.Fatalf("takeover resume flags = operator:%v correction:%v, want operator only",
			requests[0].OperatorResume, requests[0].CorrectionResume)
	}
	if got := len(recorder.recorded()); got != 0 {
		t.Fatalf("spawn calls = %d, want none beside the adopted runner", got)
	}
	if got := startIntents(t, eng, runID); got != before {
		t.Fatalf("agent.start intents = %d, want %d: reattach reused the runner", got, before)
	}
	if got := cdt855TRoadRows(t, eng, runID, "adopted attempt"); got != 1 {
		t.Fatalf("adopted-attempt road rows = %d, want one", got)
	}
}

// MUST/CDT-972 AC5: a live lease keeps the existing supervision authoritative;
// the shim probe cannot put a second client on the same parked session.
func TestCDT972ParkedHaltedLiveLeaseIsNotReattached(t *testing.T) {
	const runID = "grok-cdt-972-live-lease"
	c, _, _ := cdt972AdoptionFixture(t, runID)
	c.Now = func() time.Time { return time.Now().UTC().Add(-time.Hour) }
	candidates, err := c.takeoverSet(context.Background())
	if err != nil {
		t.Fatalf("takeoverSet: %v", err)
	}
	for _, cand := range candidates {
		if cand.RunID == runID {
			t.Fatalf("live-lease parked run was selected for a second supervisor: %+v", cand)
		}
	}
}

// MUST/CDT-972 AC1/AC5: a correction resume of a halted parked run carries
// both resume markers into the same adopted-runner road.
func TestCDT972CorrectionAdoptionCarriesResumeFlags(t *testing.T) {
	const runID = "grok-cdt-972-correction-adopt"
	c, recorder, eng := cdt972AdoptionFixture(t, runID)
	before := startIntents(t, eng, runID)
	st := stateOfRun(t, eng, runID)
	adopted, err := c.adoptCorrectionResume(context.Background(), st, hostadapter.HostGrok)
	if err != nil {
		t.Fatalf("adoptCorrectionResume: %v", err)
	}
	if !adopted {
		t.Fatal("adoptCorrectionResume did not select the live shim")
	}
	requests := recorder.startRequests()
	if len(requests) != 1 || !requests[0].OperatorResume || !requests[0].CorrectionResume {
		t.Fatalf("correction adoption requests = %+v, want operator+correction resume", requests)
	}
	if got := len(recorder.recorded()); got != 0 {
		t.Fatalf("spawn calls = %d, want none beside the adopted runner", got)
	}
	if got := startIntents(t, eng, runID); got != before {
		t.Fatalf("agent.start intents = %d, want %d", got, before)
	}
}

// MUST/CDT-972 AC1/AC5: a parked correction cannot resume without a
// supervision merely because the old chief's direct-steer door exists.
func TestCDT972ParkedCorrectionReusesAdoptedRunner(t *testing.T) {
	const runID = "grok-cdt-972-parked-correction"
	c, recorder, eng := cdt972AdoptionFixture(t, runID)
	before := startIntents(t, eng, runID)
	if err := c.Correct(context.Background(), CorrectRequest{RunID: runID, Message: "resume the parked idle session"}); err != nil {
		t.Fatalf("Correct: %v", err)
	}
	requests := recorder.startRequests()
	if len(requests) != 1 || !requests[0].OperatorResume || !requests[0].CorrectionResume {
		t.Fatalf("parked correction adoption requests = %+v, want one resumed reattach", requests)
	}
	if got := len(recorder.recorded()); got != 0 {
		t.Fatalf("spawn calls = %d, want none beside the adopted runner", got)
	}
	if got := startIntents(t, eng, runID); got != before {
		t.Fatalf("agent.start intents = %d, want %d", got, before)
	}
}

// MUST/CDT-972 AC3/AC4: only a successful start outcome proves either road;
// pending and failed intents remain for the supervision error/outcome path.
func TestCDT972ResumeProofRequiresSuccessfulStartOutcome(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		want    bool
	}{
		{"pending", `{"effect":"agent.start","intent":{}}`, false},
		{"failed", `{"effect":"agent.start","outcome":{"pid":0,"error":"boom"}}`, false},
		{"zero pid", `{"effect":"agent.start","outcome":{"pid":0,"attempt":2}}`, false},
		{"successful", `{"effect":"agent.start","outcome":{"pid":123,"attempt":2}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := []journal.Event{{Seq: 1, Kind: journal.KindSideEffect, Payload: []byte(tc.payload)}}
			if got := resumeRoadRow(events, 0); got != tc.want {
				t.Fatalf("resumeRoadRow = %v, want %v", got, tc.want)
			}
			if got := takeoverRoadRow(events, 0); got != tc.want {
				t.Fatalf("takeoverRoadRow = %v, want %v", got, tc.want)
			}
		})
	}
}

// MUST/CDT-972 AC2/AC4: the exit-143 close names its structured cause and
// leaves neither a running state nor a held slot without a runner.
func TestCDT972Exit143HaltReleasesSlot(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-972-EXIT-SLOT"
	c, _, held := cdt860RunnerChief(t, eng, runID)
	if held != 1 {
		t.Fatalf("seeded held slots = %d, want one", held)
	}
	st := stateOfRun(t, eng, runID)
	cause := "runner exited (code 143; SIGTERM from our own suspend/stop/restart step)"
	if err := c.cdt967HaltExit(context.Background(), st, cause); err != nil {
		t.Fatalf("cdt967HaltExit: %v", err)
	}
	after := stateOfRun(t, eng, runID)
	if after.Status == journal.StatusRunning || after.Halt == nil {
		t.Fatalf("exit close left running without a runner: %+v", after)
	}
	if after.Halt.Detail != cause || !strings.Contains(after.Halt.Detail, "SIGTERM") {
		t.Fatalf("exit halt detail = %q, want %q", after.Halt.Detail, cause)
	}
	if got := heldSlots(t, c, runID); got != 0 {
		t.Fatalf("held slots after exit close = %d, want zero", got)
	}
}
