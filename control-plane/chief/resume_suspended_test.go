package chief

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// ---------------------------------------------------------------------------
// SPEC-054 CDT-834 — the resume of a parked run
// ---------------------------------------------------------------------------

// seedPark parks a seeded running run with the verb's own machine fold: the
// running shape the takeover seeds (claim, start, the recorded spawn argv) plus
// the journaled session row when sessionID is not empty, then run_suspended with
// the slot release and the lease release in the same transaction. lost is what
// the park records as ended (AC4).
func seedPark(t *testing.T, eng *journal.Engine, runID, command, sessionID string,
	lost []journal.Blocker) *journal.State {
	t.Helper()
	seedTakeoverRunningCaps(t, eng, runID, takeoverOwner, command, 0, 0)
	if sessionID != "" {
		seedSessionRow(t, eng, runID, sessionID, true)
	}
	m := run.New(eng, runID)
	if err := m.SuspendClose(context.Background(), takeoverOwner, 1, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator", Lost: lost}); err != nil {
		t.Fatalf("park %s: %v", runID, err)
	}
	st := stateOfRun(t, eng, runID)
	if st.Name() != "suspended" {
		t.Fatalf("seeded state = %s, want suspended", st.Name())
	}
	return st
}

// stateOfRun replays one run and fails the test on a replay error.
func stateOfRun(t *testing.T, eng *journal.Engine, runID string) *journal.State {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatalf("replay %s: %v", runID, err)
	}
	return st
}

// eventsOf reads one run's journal rows.
func eventsOf(t *testing.T, eng *journal.Engine, runID string) []journal.Event {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatalf("events %s: %v", runID, err)
	}
	return events
}

// rowTS answers the stamp of one run's newest row of one kind, "" when it
// carries none.
func rowTS(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) string {
	t.Helper()
	ts := ""
	for _, ev := range eventsOf(t, eng, runID) {
		if ev.Kind == kind {
			ts = ev.TS
		}
	}
	return ts
}

// slotsOf reads the chief's slot ledger.
func slotsOf(t *testing.T, c *Chief) []queue.Slot {
	t.Helper()
	slots, err := c.Queue.Slots(context.Background())
	if err != nil {
		t.Fatalf("slot ledger: %v", err)
	}
	return slots
}

// heldSlots counts the ledger's held rows that name one run.
func heldSlots(t *testing.T, c *Chief, runID string) int {
	t.Helper()
	n := 0
	for _, s := range slotsOf(t, c) {
		if s.RunID == runID && s.State == queue.SlotHeld {
			n++
		}
	}
	return n
}

// acpLoadFrame is the session/load frame of one handshake: its method and the
// session id it names, read out of the frames the client writes.
func acpLoadFrame(t *testing.T, frames []string) (method, sessionID string) {
	t.Helper()
	for _, f := range frames {
		var frame struct {
			Method string `json:"method"`
			Params struct {
				SessionID string `json:"sessionId"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(f), &frame) != nil {
			continue
		}
		if frame.Method == "session/load" {
			return frame.Method, frame.Params.SessionID
		}
	}
	return "", ""
}

// AC2: the resume of a parked run is the same attempt over the CDT-760 seam. The
// verb derives the host from the start record and the session id from the
// journaled agent.session row, the spawn's handshake loads that id with ACP
// session/load, no premise rides it, and the journal gains no second claim row.
// The prompt of AC8 names every item the park recorded as ended.
func TestResumeFromSuspendedLoadsTheSameSession(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedPark(t, eng, "CDT-834", "grok", "sess-77", []journal.Blocker{
		{Kind: journal.BlockerSubagent, Name: "ic5-impl"},
		{Kind: journal.BlockerShell, Name: "npm test"},
	})

	res, err := c.Resume(context.Background(), "CDT-834")
	if err != nil {
		t.Fatalf("resume the parked run: %v", err)
	}
	if res.RunID != "CDT-834" || !res.Resumed {
		t.Fatalf("resume = %+v, want the same run id resumed", res)
	}

	call := callFor(t, ag, "CDT-834")
	if call.Request.Command != "grok" {
		t.Errorf("resume command = %q, want the host the start record names", call.Request.Command)
	}
	if call.Request.Host != "grok" {
		t.Errorf("resume host = %q, want grok, so the resume rides the admission gate",
			call.Request.Host)
	}
	if !call.Request.OperatorResume {
		t.Error("the resume of a parked run carried no operator switch")
	}
	if call.Request.Premise != "" {
		t.Errorf("the resume carried premise %q, want none: the session is already opened",
			call.Request.Premise)
	}
	if call.Request.Handshake == nil {
		t.Fatal("the resume carried no client handshake: grok's resume loads the session " +
			"over the ACP transport")
	}
	method, sessionID := acpLoadFrame(t, call.Request.Handshake("/tmp/wt-834"))
	if method != "session/load" || sessionID != "sess-77" {
		t.Errorf("the resume handshake loads %q of %q, want session/load of sess-77",
			method, sessionID)
	}
	for _, want := range []string{"ic5-impl", "npm test"} {
		if !strings.Contains(call.Request.Continue, want) {
			t.Errorf("the AC8 prompt %q names no %s", call.Request.Continue, want)
		}
	}
	// AC1 (SPEC-054 ### CDT-912): the parked run's prompt opens by naming its own
	// run and ticket, and names no premise phrase the journal cannot back.
	if want := "You are chiefd run CDT-834 working ticket " + takeoverTicket + ". "; !strings.HasPrefix(call.Request.Continue, want) {
		t.Errorf("the parked run's prompt %q does not open with %q (AC1)",
			call.Request.Continue, want)
	}
	if strings.Contains(call.Request.Continue, "(`") {
		t.Errorf("the parked run's prompt %q names a premise the journal records none of",
			call.Request.Continue)
	}

	// The journal proof: one claim row (the seed's), one resume row, and the
	// same attempt on the other side.
	if n := countRows(t, eng, "CDT-834", journal.KindRunClaimed, ""); n != 1 {
		t.Errorf("run_claimed rows = %d, want the seed's one (AC2)", n)
	}
	if n := countRows(t, eng, "CDT-834", journal.KindRunResumed, ""); n != 1 {
		t.Errorf("run_resumed rows = %d, want exactly one", n)
	}
	st := stateOfRun(t, eng, "CDT-834")
	if st.Name() != string(journal.StatusRunning) {
		t.Fatalf("state after the resume = %s, want running", st.Name())
	}
	if st.ClaimCount != 1 {
		t.Errorf("claims = %d, want 1: the resume is the same attempt", st.ClaimCount)
	}
	if st.Suspend != nil {
		t.Errorf("the resume left the suspension record: %+v", st.Suspend)
	}
}

// AC2/D3: the resume from suspended spends no retry budget. The row carries the
// marker, no halt is written, and the attempt boundary moves to the resume row.
func TestResumeFromSuspendedSpendsNoBudget(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	before := seedPark(t, eng, "CDT-834-NB", "grok", "sess-1", nil)
	if len(before.Halts) != 0 {
		t.Fatalf("the seeded park wrote halts: %+v", before.Halts)
	}

	if _, err := c.Resume(context.Background(), "CDT-834-NB"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	st := stateOfRun(t, eng, "CDT-834-NB")
	if len(st.Halts) != 0 {
		t.Errorf("the resume wrote halts: %+v, want none (D1)", st.Halts)
	}
	resumeTS := rowTS(t, eng, "CDT-834-NB", journal.KindRunResumed)
	if st.AttemptTS != resumeTS {
		t.Errorf("attempt boundary = %q, want the resume row's stamp %q (D3)",
			st.AttemptTS, resumeTS)
	}
	var marker bool
	for _, ev := range eventsOf(t, eng, "CDT-834-NB") {
		if ev.Kind == journal.KindRunResumed &&
			strings.Contains(string(ev.Payload), `"no_budget":true`) {
			marker = true
		}
	}
	if !marker {
		t.Error("the run_resumed row carries no no-budget marker (AC2)")
	}
}

// AC5: a parked run is free. It holds no slot in the ledger, and its parked
// window sits below the attempt boundary the resume writes, so the wallclock cap
// counts none of the parked time (D3).
func TestSuspendedRunHoldsNoSlotAndCountsNoWallclock(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedTakeoverRunningCaps(t, eng, "CDT-834-FREE", takeoverOwner, "grok", 3600, 0)
	seedSessionRow(t, eng, "CDT-834-FREE", "sess-5", true)
	c.Queue = queue.New(eng)
	if granted, err := c.Queue.Grant(context.Background(), takeoverOwner, 1,
		queue.Request{RunID: "CDT-834-FREE", Runner: "CDT-834-FREE",
			Model: takeoverModel, Host: "grok"}); err != nil || !granted {
		t.Fatalf("grant the run its slot: granted=%v err=%v", granted, err)
	}

	if _, err := c.Suspend(context.Background(), "CDT-834-FREE", false); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if n := heldSlots(t, c, "CDT-834-FREE"); n != 0 {
		t.Errorf("the parked run holds %d slots, want none (AC5)", n)
	}
	parkedTS := stateOfRun(t, eng, "CDT-834-FREE").Suspend.TS

	if _, err := c.Resume(context.Background(), "CDT-834-FREE"); err != nil {
		t.Fatalf("resume the parked run: %v", err)
	}
	st := stateOfRun(t, eng, "CDT-834-FREE")
	if st.Name() != string(journal.StatusRunning) {
		t.Fatalf("state = %s, want running", st.Name())
	}
	if st.AttemptTS < parkedTS {
		t.Errorf("attempt boundary = %q sits below the park stamp %q: the wallclock window "+
			"would count the parked time (D3)", st.AttemptTS, parkedTS)
	}
	if st.WallclockCapS != 3600 {
		t.Errorf("wallclock cap = %d, want the run's journaled 3600 to stand", st.WallclockCapS)
	}
}

// AC6: a load that fails halts the run by name and opens nothing fresh. The verb
// surfaces the failure, the run lands in halted:handshake_failed with a detail
// that names session/load, and the journal gains no second claim row. The way
// forward stays the resume of the same session.
func TestResumeFromSuspendedLoadFailureHaltsWithoutAFreshSession(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{loadFails: map[string]string{
		"CDT-834-AC6": "the host refused the session/load frame for sess-9",
	}}
	c := newActionsChief(t, eng, ag)
	seedPark(t, eng, "CDT-834-AC6", "grok", "sess-9", nil)

	_, err := c.Resume(context.Background(), "CDT-834-AC6")
	if !errors.Is(err, agent.ErrHandshakeFailed) {
		t.Fatalf("resume err = %v, want %v", err, agent.ErrHandshakeFailed)
	}
	st := stateOfRun(t, eng, "CDT-834-AC6")
	if st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want halted:handshake_failed", st.Name())
	}
	if st.Halt == nil || !strings.Contains(st.Halt.Detail, "session/load") {
		t.Errorf("the halt %+v carries no detail naming session/load", st.Halt)
	}
	if n := countRows(t, eng, "CDT-834-AC6", journal.KindRunClaimed, ""); n != 1 {
		t.Errorf("run_claimed rows = %d, want the seed's one: chiefd opened no fresh session",
			n)
	}
	call := callFor(t, ag, "CDT-834-AC6")
	_, sessionID := acpLoadFrame(t, call.Request.Handshake("/tmp/wt-834"))
	if sessionID != "sess-9" {
		t.Errorf("the failed resume loaded %q, want the run's own sess-9", sessionID)
	}

	// The way forward is the same-session resume: the named halt admits it, so
	// the verb reaches the seam again instead of refusing the state.
	ag.loadFails = nil
	if _, err := c.Resume(context.Background(), "CDT-834-AC6"); err != nil {
		t.Errorf("the second resume: %v, want the same-session resume to be the way forward",
			err)
	}
	if st := stateOfRun(t, eng, "CDT-834-AC6"); st.Name() != "running" {
		t.Errorf("state after the second resume = %s, want running", st.Name())
	}
}

// AC2's refusal: a parked run whose journal names no session id cannot be
// resumed — chiefd never guesses a session. The run stays parked and nothing
// spawns.
func TestResumeFromSuspendedRefusesWithoutAJournaledSession(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedPark(t, eng, "CDT-834-NOSESS", "grok", "", nil)

	_, err := c.Resume(context.Background(), "CDT-834-NOSESS")
	if !errors.Is(err, ErrNoJournaledSession) {
		t.Fatalf("resume err = %v, want %v", err, ErrNoJournaledSession)
	}
	if st := stateOfRun(t, eng, "CDT-834-NOSESS"); st.Name() != "suspended" {
		t.Errorf("the refused resume moved the run to %s, want suspended", st.Name())
	}
	if n := len(ag.recorded()); n != 0 {
		t.Errorf("the refused resume spawned %d runs, want none", n)
	}
}
