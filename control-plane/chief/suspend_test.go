package chief

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// seedRunningWithSlot leaves a running run that holds its spawn slot: the
// shape suspend parks. The host command names the matrix host the detail's
// resume cell reads.
func seedRunningWithSlot(t *testing.T, c *Chief, eng *journal.Engine, runID, host string) {
	t.Helper()
	ctx := context.Background()
	m, token := claimAs(t, eng, runID, takeoverOwner)
	if err := m.StartWithCaps(ctx, takeoverOwner, token, takeoverModel, 0, 0); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, host)
	granted, err := c.Queue.Grant(ctx, takeoverOwner, token, queue.Request{
		RunID: runID, Runner: takeoverOwner, Model: takeoverModel, Host: host})
	if err != nil || !granted {
		t.Fatalf("grant %s: granted=%v err=%v", runID, granted, err)
	}
}

// AC1 + AC5 (SPEC-054): the suspend verb parks a running run — the intent
// pair, run_suspended, and the slot release in one fold — and every reader
// says so: the run status, the board, and the detail. The lease goes with the
// runner (D6), so nothing scans the park.
func TestSuspendEndsTheRunnerAtTheBoundaryAndFreesTheSlot(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	seedRunningWithSlot(t, c, eng, "r-park", "grok")

	got := post(t, srv, "/v1/runs/r-park/suspend", "")
	if !strings.Contains(string(got), `"suspended":true`) {
		t.Errorf("suspend = %s, want the park on the same run id", got)
	}

	if name := stateName(t, eng, "r-park"); name != "suspended" {
		t.Errorf("state after suspend = %s, want suspended", name)
	}
	if n := countRows(t, eng, "r-park", journal.KindRunSuspended, ""); n != 1 {
		t.Errorf("suspend wrote %d run_suspended rows, want exactly one", n)
	}
	if n := countRows(t, eng, "r-park", journal.KindSideEffect, agent.EffectSuspend); n != 2 {
		t.Errorf("the suspend journaled %d agent.suspend rows, want the intent and its outcome", n)
	}
	// AC5: the slot closes in the same transaction as the row.
	if n := countRows(t, eng, "r-park", journal.KindSideEffect, queue.EffectRelease); n != 2 {
		t.Errorf("the suspend closed %d slot rows, want the release intent and its outcome", n)
	}
	// D6: the parked run carries no lease owner.
	if _, err := run.New(eng, "r-park").ReadLease(context.Background()); !errors.Is(err,
		journal.ErrNoLease) {
		t.Errorf("the parked run's lease = %v, want journal.ErrNoLease", err)
	}

	rs, err := c.Run(context.Background(), "r-park")
	if err != nil {
		t.Fatal(err)
	}
	if rs.State != "suspended" || rs.Slot != queue.SlotReleased {
		t.Errorf("the run status = %s slot %q, want suspended with a released slot",
			rs.State, rs.Slot)
	}
	if rs.Suspend == nil || rs.Suspend.Seq == 0 {
		t.Errorf("the run status carries no suspension record: %+v", rs.Suspend)
	}
	if rs.NeedsOperator {
		t.Errorf("the parked run asks the operator; a deliberate park asks nothing")
	}
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].State != "suspended" {
		t.Errorf("the board = %+v, want one suspended row", runs)
	}

	d, err := c.Detail(context.Background(), "r-park")
	if err != nil {
		t.Fatal(err)
	}
	if d.State != "suspended" || d.Suspend == nil {
		t.Errorf("the detail = %s with suspension %+v, want the parked row", d.State, d.Suspend)
	}
	if want := hostadapter.ResumeRoute("grok"); d.ResumeSupported != want {
		t.Errorf("the detail's resume cell = %v, want the matrix verdict %v",
			d.ResumeSupported, want)
	}
	// The park is a state, never a halt: the halt scan finds nothing to page.
	halts, err := c.ScanHalts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(halts) != 0 {
		t.Errorf("the park appeared on the halt card: %+v", halts)
	}
	// The served row says the same over the API.
	body := get(t, srv, "/v1/runs/r-park")
	if !strings.Contains(string(body), `"state":"suspended"`) {
		t.Errorf("GET /v1/runs/r-park = %s, want the suspended state", body)
	}
}

// AC1 (SPEC-054): every state outside running refuses the park with a named,
// distinct reason, each typed for the API's conflict answer, and nothing lands
// in the journal.
func TestSuspendRefusalsAreNamedAndTyped(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	ctx := context.Background()

	// claimed — no runner recorded to unload.
	claimAs(t, eng, "r-claim", takeoverOwner)
	// a named halt — a failure, not a park.
	seedRoutedRun(t, eng, "r-halt", "grok", "", "halted")
	// the terminal states.
	seedRoutedRun(t, eng, "r-done", "grok", "", "completed")
	seedRoutedRun(t, eng, "r-failed", "grok", "", "failed")
	// already parked.
	seedRunningWithSlot(t, c, eng, "r-twice", "grok")
	if _, err := c.Suspend(ctx, "r-twice", false); err != nil {
		t.Fatalf("the first suspend of r-twice: %v", err)
	}

	cases := []struct {
		runID string
		is    error
		want  string
		// parks is the run_suspended count the refusal leaves behind: one for
		// the run already parked, none for every run the refusal never touched.
		parks int
	}{
		{"r-claim", ErrNotSuspendable, "claimed", 0},
		{"r-halt", ErrNotSuspendable, "halted:stalled", 0},
		{"r-done", journal.ErrTerminalState, "completed", 0},
		{"r-failed", journal.ErrTerminalState, "failed", 0},
		{"r-twice", ErrAlreadySuspended, "suspended", 1},
	}
	for _, tc := range cases {
		_, err := c.Suspend(ctx, tc.runID, false)
		if !errors.Is(err, tc.is) {
			t.Errorf("suspend %s = %v, want %v", tc.runID, err, tc.is)
		}
		if err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("suspend %s = %q, want the reason to name %q", tc.runID, err, tc.want)
		}
		status, body := postStatus(t, srv, "/v1/runs/"+tc.runID+"/suspend", "")
		if status != http.StatusConflict {
			t.Errorf("POST suspend %s = %d %s, want 409", tc.runID, status, body)
		}
		if n := countRows(t, eng, tc.runID, journal.KindRunSuspended, ""); n != tc.parks {
			t.Errorf("the refused suspend of %s left %d run_suspended rows, want %d",
				tc.runID, n, tc.parks)
		}
	}
	// A force on a refused state is the same refusal: force answers the
	// boundary report, never the state gate.
	if _, err := c.Suspend(ctx, "r-halt", true); !errors.Is(err, ErrNotSuspendable) {
		t.Errorf("a forced suspend of a halted run = %v, want the named refusal", err)
	}
	// The verb reads the state before it writes: a run id the journal holds no
	// row for is the unknown run, not a park.
	if _, err := c.Suspend(ctx, "r-none", false); !errors.Is(err, ErrUnknownRun) {
		t.Errorf("suspend of an unknown run = %v, want ErrUnknownRun", err)
	}
	// `?force=` takes a bool alone.
	status, body := postStatus(t, srv, "/v1/runs/r-halt/suspend?force=yes", "")
	if status != http.StatusBadRequest || !strings.Contains(string(body), "force") {
		t.Errorf("POST suspend ?force=yes = %d %s, want the named 400", status, body)
	}
}

// AC7 (SPEC-054): a suspended run keeps the operator's Stop. The park left no
// runner to signal and no slot to close, so the verb lands the named halt
// alone — no agent.stop rows, no slot rows — and the closed run answers a
// second stop with the named refusal.
func TestStopFromSuspendedClosesTheParkedRun(t *testing.T) {
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const runID = "CDT-834-STOP"
	seedPark(t, eng, runID, "grok", "sess-1", nil)
	ctx := context.Background()

	res, err := c.Stop(ctx, runID)
	if err != nil {
		t.Fatalf("stop a suspended run: %v", err)
	}
	if res.RunID != runID || res.Halted != run.ReasonOperatorHalt {
		t.Errorf("stop = %+v, want the named operator halt on the same run", res)
	}
	if name := stateName(t, eng, runID); name != "halted:operator_halt" {
		t.Errorf("state after the stop = %s, want halted:operator_halt", name)
	}
	if n := countRows(t, eng, runID, journal.KindRunHalted, ""); n != 1 {
		t.Errorf("the stop wrote %d run_halted rows, want exactly one", n)
	}
	// Nothing implies a signal, and the park's slot stays released.
	if n := countRows(t, eng, runID, journal.KindSideEffect, agent.EffectStop); n != 0 {
		t.Errorf("the stop of a parked run wrote %d agent.stop rows, want none", n)
	}
	if n := countRows(t, eng, runID, journal.KindSideEffect, queue.EffectRelease); n != 0 {
		t.Errorf("the stop of a parked run wrote %d slot rows, want none", n)
	}
	if n := countRows(t, eng, runID, journal.KindRunSuspended, ""); n != 1 {
		t.Errorf("the stop moved the park's own row: %d run_suspended rows, want one", n)
	}
	if _, err := c.Stop(ctx, runID); err != nil {
		t.Errorf("the idempotent second stop = %v, want success", err)
	}
	if n := countRows(t, eng, runID, journal.KindRunHalted, ""); n != 1 {
		t.Errorf("the second stop wrote another halt row: %d", n)
	}
}

// AC4 (SPEC-054): the boundary report refuses the park by every blocker's own
// name, and force=true records the lost items in the run_suspended row.
func TestSuspendNamesTheSessionBlockers(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	lost := []journal.Blocker{
		{Kind: journal.BlockerSubagent, Name: "ic5-impl"},
		{Kind: journal.BlockerShell, Name: "npm test"},
	}
	c.SuspendReport = func(_ context.Context, runID string) ([]journal.Blocker, error) {
		if runID != "r-blocked" {
			return nil, nil
		}
		return lost, nil
	}
	ctx := context.Background()
	seedRunningWithSlot(t, c, eng, "r-blocked", "grok")

	_, err := c.Suspend(ctx, "r-blocked", false)
	if !errors.Is(err, ErrSuspendBlocked) {
		t.Fatalf("suspend with blockers = %v, want ErrSuspendBlocked", err)
	}
	for _, name := range []string{"ic5-impl", "npm test", "subagent", "shell"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the blocker refusal %q names neither the kind nor the item %q", err, name)
		}
	}
	// The refusal writes nothing: the run keeps running and keeps its slot.
	if name := stateName(t, eng, "r-blocked"); name != "running" {
		t.Errorf("the refused park left %s, want running", name)
	}
	if n := countRows(t, eng, "r-blocked", journal.KindRunSuspended, ""); n != 0 {
		t.Errorf("the refused park wrote %d run_suspended rows, want none", n)
	}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 1 || slots[0].State != queue.SlotHeld {
		t.Errorf("the refused park left the ledger %+v, want the held slot", slots)
	}

	// force=true parks the run and records every lost item (AC4).
	res, err := c.Suspend(ctx, "r-blocked", true)
	if err != nil {
		t.Fatalf("forced suspend: %v", err)
	}
	if !res.Suspended || !res.Forced || len(res.Lost) != 2 {
		t.Errorf("forced suspend = %+v, want the park with both items recorded", res)
	}
	rs, err := c.Run(ctx, "r-blocked")
	if err != nil {
		t.Fatal(err)
	}
	if rs.Suspend == nil || !rs.Suspend.Forced || len(rs.Suspend.Lost) != 2 {
		t.Fatalf("the parked row carries no forced record with its items: %+v", rs.Suspend)
	}
	for i, b := range rs.Suspend.Lost {
		if b.Kind != lost[i].Kind || b.Name != lost[i].Name {
			t.Errorf("the parked row's item %d = %+v, want %+v", i, b, lost[i])
		}
	}
	// The row's own payload carries them, replayed from the journal.
	events, err := eng.Events(ctx, "r-blocked")
	if err != nil {
		t.Fatal(err)
	}
	var payload journal.SuspendPayload
	for _, ev := range events {
		if ev.Kind == journal.KindRunSuspended {
			if err := json.Unmarshal(ev.Payload, &payload); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !payload.Forced || len(payload.Lost) != 2 || payload.Lost[0].Name != "ic5-impl" {
		t.Errorf("the run_suspended payload = %+v, want the forced park with both items", payload)
	}
}
