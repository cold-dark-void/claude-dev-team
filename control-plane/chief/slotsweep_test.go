package chief

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 CDT-838 AC2 and AC3: the takeover scan sweeps the slot ledger, and
// the queue surface reads the ledger the sweep repaired. The fixtures below
// seed the leak the live incident carried — a run whose state moved on a chiefd
// that released nothing — and the scan is the recovery.

// grantSlot takes one running run through the gate so its slot reads held. The
// machine it returns carries no slot seam: these fixtures are the pre-fix shape,
// where a halt, completion, or failure wrote no release.
func grantSlot(t *testing.T, eng *journal.Engine, runID string) (*run.Machine, int64) {
	t.Helper()
	ctx := context.Background()
	m, token := claim(t, eng, runID)
	if err := m.Start(ctx, takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	q := queue.New(eng)
	granted, err := q.Grant(ctx, takeoverOwner, token, queue.Request{
		RunID: runID, Runner: runID, Model: takeoverModel, Host: "testhost",
	})
	if err != nil || !granted {
		t.Fatalf("grant %s: %v (granted %v)", runID, err, granted)
	}
	return m, token
}

// slotOf is one run's slot state on the ledger the surface serves.
func slotOf(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	slots, err := queue.New(eng).Slots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range slots {
		if s.RunID == runID {
			return s.State
		}
	}
	return ""
}

// releaseCauseOf is the cause the run's newest slot.release intent names — the
// AC2 proof that the sweep journaled why it released.
func releaseCauseOf(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	cause, found := "", false
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect || !ev.IntentRow() {
			continue
		}
		var ef journal.Effect
		if err := json.Unmarshal(ev.Payload, &ef); err != nil || ef.Effect != journal.EffectSlotRelease {
			continue
		}
		var payload struct {
			Cause string `json:"cause"`
		}
		if err := json.Unmarshal(ef.Intent, &payload); err != nil {
			t.Fatalf("release intent payload: %v", err)
		}
		cause, found = payload.Cause, true
	}
	if !found {
		t.Fatalf("run %s carries no slot.release intent row", runID)
	}
	return cause
}

// AC5 (SPEC-054): a suspended run is free. The suspend fold closes the slot in
// its own transaction; the sweep is the backstop for a slot an older chiefd
// left held on a run the journal parks — the leak shape below, where the park
// writes no release. The scan releases it, names the park as the cause, and
// spawns nothing for the parked run (D6).
func TestTheSweepReleasesASuspendedRunsSlot(t *testing.T) {
	eng := newEngine(t)
	seam := &fakeAgent{}
	c := newTestChief(t, eng, seam, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()

	m, token := grantSlot(t, eng, "sweep-suspended")
	if err := m.SuspendClose(ctx, takeoverOwner, token, 0, "", nil,
		journal.SuspendPayload{Detail: "the leak"}); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if got := slotOf(t, eng, "sweep-suspended"); got != queue.SlotHeld {
		t.Fatalf("slot after the park = %q, want the leaked held row", got)
	}

	var log bytes.Buffer
	takeoverLog = &log
	t.Cleanup(func() { takeoverLog = os.Stdout })
	if _, err := c.TakeoverScan(ctx); err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := slotOf(t, eng, "sweep-suspended"); got != queue.SlotReleased {
		t.Errorf("the sweep left the parked run's slot %q, want released", got)
	}
	if got := releaseCauseOf(t, eng, "sweep-suspended"); got != string(journal.StatusSuspended) {
		t.Errorf("the sweep's release cause = %q, want %q", got, journal.StatusSuspended)
	}
	if got := seam.requests(); len(got) != 0 {
		t.Errorf("the scan spawned %+v for the parked run, want nothing (D6)", got)
	}
}

// AC2: the scan releases the held slot of halted, failed, completed, and
// parked runs, including premise_undelivered, and names each cause on the
// release row.
func TestTakeoverScanSweepsTheLeakedSlots(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()

	parked := "sweep-parked"
	for _, tc := range []struct {
		runID string
		move  func(m *run.Machine, token int64) error
		cause string
	}{
		{"sweep-halted", func(m *run.Machine, tok int64) error {
			return m.Halt(ctx, takeoverOwner, tok, run.ReasonOperatorHalt, "the leak")
		}, "halted:operator_halt"},
		{"sweep-premise", func(m *run.Machine, tok int64) error {
			return m.Halt(ctx, takeoverOwner, tok, run.ReasonPremiseUndelivered, "the leak")
		}, "halted:premise_undelivered"},
		{"sweep-failed", func(m *run.Machine, tok int64) error {
			return m.Fail(ctx, takeoverOwner, tok, "the leak")
		}, "failed"},
		{"sweep-completed", func(m *run.Machine, tok int64) error {
			return m.Complete(ctx, takeoverOwner, tok, nil, nil)
		}, "completed"},
		{parked, func(m *run.Machine, tok int64) error {
			return m.Halt(ctx, takeoverOwner, tok, run.ReasonWorkflowHalt, "the operator's card")
		}, "halted:workflow_halt"},
	} {
		m, token := grantSlot(t, eng, tc.runID)
		if err := tc.move(m, token); err != nil {
			t.Fatalf("move %s: %v", tc.runID, err)
		}
		if got := slotOf(t, eng, tc.runID); got != queue.SlotHeld {
			t.Fatalf("%s slot after the move = %q, want the leaked held row", tc.runID, got)
		}
	}

	var log bytes.Buffer
	takeoverLog = &log
	t.Cleanup(func() { takeoverLog = os.Stdout })
	if _, err := c.TakeoverScan(ctx); err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}

	for _, tc := range []struct{ runID, cause string }{
		{"sweep-halted", "halted:operator_halt"},
		{"sweep-premise", "halted:premise_undelivered"},
		{"sweep-failed", "failed"},
		{"sweep-completed", "completed"},
		{parked, "halted:workflow_halt"},
	} {
		if got := slotOf(t, eng, tc.runID); got != queue.SlotReleased {
			t.Errorf("%s slot = %q, want released by the sweep", tc.runID, got)
		}
		if got := releaseCauseOf(t, eng, tc.runID); got != tc.cause {
			t.Errorf("%s release cause = %q, want the state %q", tc.runID, got, tc.cause)
		}
	}
	for _, want := range []string{"sweep-halted", "sweep-premise", "sweep-failed", "sweep-completed", parked} {
		if got := log.String(); !strings.Contains(got, want) {
			t.Errorf("the sweep logged no line for %s: %q", want, got)
		}
	}
}

// AC2: the sweep never touches a run the same pass re-supervises. A
// halted:stalled run is in the selection set, and its held slot is the grant
// its re-admission rides.
func TestSlotSweepLeavesTheResupervisedRun(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()

	const runID = "sweep-stalled"
	m, token := grantSlot(t, eng, runID)
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonStalled, "no heartbeat"); err != nil {
		t.Fatalf("the stalled halt: %v", err)
	}
	cands, err := c.takeoverSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resupervised := map[string]bool{}
	for _, cand := range cands {
		resupervised[cand.RunID] = true
	}
	if !resupervised[runID] {
		t.Fatal("the stalled run is not in the pass's selection set")
	}
	if got := c.sweepSlots(ctx, resupervised); len(got) != 0 {
		t.Fatalf("the sweep released %d slots, want none — the pass owns this run", len(got))
	}
	if got := slotOf(t, eng, runID); got != queue.SlotHeld {
		t.Fatalf("slot = %q, want held", got)
	}

	// Out of the pass's hands, the same slot is swept: the rule is the state,
	// and the pass's own run is the only carve-out.
	if got := c.sweepSlots(ctx, nil); len(got) != 1 {
		t.Fatalf("the sweep released %d slots, want the stalled run's", len(got))
	}
	if got := slotOf(t, eng, runID); got != queue.SlotReleased {
		t.Fatalf("slot = %q, want released", got)
	}
	if got := releaseCauseOf(t, eng, runID); got != "halted:stalled" {
		t.Fatalf("release cause = %q, want halted:stalled", got)
	}
}

// AC2: a run whose state the pass cannot read is left alone — the sweep writes
// nothing on a journal it cannot replay.
func TestSlotSweepSkipsAnUnreadableRun(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()

	const runID = "sweep-poison"
	m, token := grantSlot(t, eng, runID)
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonLeaseLost, "the leak"); err != nil {
		t.Fatalf("the halt: %v", err)
	}
	// Poison the journal: a second run_started row is unreadable to the replay.
	ev, err := journal.NewEvent(runID, journal.KindRunStarted, journal.StartPayload{StallLimitS: 60})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, ev); err != nil {
		t.Fatalf("append the poison row: %v", err)
	}
	if _, err := eng.RunState(ctx, runID); err == nil {
		t.Fatal("the fixture journal replays, want the poison row to break it")
	}
	if got := c.sweepSlots(ctx, nil); len(got) != 0 {
		t.Fatalf("the sweep released %d slots on an unreadable run, want none", len(got))
	}
	if got := slotOf(t, eng, runID); got != queue.SlotHeld {
		t.Fatalf("slot = %q, want the held row left standing", got)
	}
}

// AC3: GET /v1/queue never shows held for a run that is not running, claimed,
// or parked. The rows the surface serves are the rows the caps fold, so the
// sweep's repair is what the surface reads — no serve-time mask.
func TestQueueSurfaceShowsNoHeldForADeadRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		move func(context.Context, *run.Machine, int64) error
	}{
		{"failed", func(ctx context.Context, m *run.Machine, token int64) error {
			return m.Fail(ctx, takeoverOwner, token, "the leak")
		}},
		{"halted", func(ctx context.Context, m *run.Machine, token int64) error {
			return m.Halt(ctx, takeoverOwner, token, run.ReasonWorkflowHalt, "the leak")
		}},
		{"suspended", func(ctx context.Context, m *run.Machine, token int64) error {
			return m.SuspendClose(ctx, takeoverOwner, token, 0, "", nil, journal.SuspendPayload{Detail: "the leak"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			ctx := context.Background()
			runID := "sweep-surface-" + tc.name
			m, token := grantSlot(t, eng, runID)
			if err := tc.move(ctx, m, token); err != nil {
				t.Fatalf("move %s: %v", tc.name, err)
			}
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)

			if body := slotsBody(t, srv); !strings.Contains(body, queue.SlotHeld) {
				t.Fatalf("the surface before the sweep carries no held row: %s", body)
			}
			if _, err := c.TakeoverScan(ctx); err != nil {
				t.Fatalf("TakeoverScan: %v", err)
			}
			body := slotsBody(t, srv)
			if strings.Contains(body, queue.SlotHeld) {
				t.Fatalf("the surface after the sweep still shows held: %s", body)
			}
			if !strings.Contains(body, runID) || !strings.Contains(body, queue.SlotReleased) {
				t.Fatalf("the surface does not show the released row: %s", body)
			}
		})
	}
}

// slotsBody is the GET /v1/queue body.
func slotsBody(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	res, err := http.Get(srv.URL + "/v1/queue")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/queue = %d: %s", res.StatusCode, raw)
	}
	return string(raw)
}

// AC2: the sweep's release is fenced on the state it re-reads inside its own
// transaction. A run the operator resumed between the scan's read and that write
// keeps its slot — the check-then-act window the scan's own read leaves open is
// closed by the release path's re-read.
func TestSlotSweepReleaseRefusesARunThatResumed(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()

	const runID = "sweep-resumed"
	m, token := grantSlot(t, eng, runID)
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonStalled, "no heartbeat"); err != nil {
		t.Fatalf("the stalled halt: %v", err)
	}
	if err := m.Resume(ctx, takeoverOwner, token); err != nil {
		t.Fatalf("the operator's resume: %v", err)
	}
	released, err := c.Queue.ReleaseSwept(ctx, runID, "halted:stalled", sweepReleasesState)
	if err != nil {
		t.Fatalf("ReleaseSwept on the resumed run: %v", err)
	}
	if released {
		t.Fatal("the sweep released a running run's slot, want the refusal")
	}
	if got := slotOf(t, eng, runID); got != queue.SlotHeld {
		t.Fatalf("slot = %q, want held — the resumed run keeps its seat", got)
	}
}

// CDT-920 AC5: a stalled admission can leave a waiting row on a run that halted
// before it ever got the slot. The takeover sweep closes the open wait as well
// as a held slot, so `/v1/queue` never serves a waiting row for a dead run.
func TestCDT920SweepClosesAHaltedRunsWaitingSlot(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Queue = queue.New(eng)
	root, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	writeModelMap(t, root, `{"version":1,"concurrency":2,"host_run_limit":{"grok":1}}`)
	ctx := context.Background()

	holder, holderToken := claimAs(t, eng, "CDT-920-HOLDER", "node-agent-1")
	if err := holder.Start(ctx, "node-agent-1", holderToken, takeoverModel); err != nil {
		t.Fatal(err)
	}
	if granted, err := c.Queue.Grant(ctx, "node-agent-1", holderToken, queue.Request{
		RunID: "CDT-920-HOLDER", Runner: "CDT-920-HOLDER", Model: takeoverModel, Host: "grok",
	}); err != nil || !granted {
		t.Fatalf("holder grant = %v, %v", granted, err)
	}

	waiter, waiterToken := claimAs(t, eng, "CDT-920-WAITER", "node-agent-2")
	if err := waiter.Start(ctx, "node-agent-2", waiterToken, takeoverModel); err != nil {
		t.Fatal(err)
	}
	if granted, err := c.Queue.Grant(ctx, "node-agent-2", waiterToken, queue.Request{
		RunID: "CDT-920-WAITER", Runner: "CDT-920-WAITER", Model: takeoverModel, Host: "grok",
	}); err != nil || granted {
		t.Fatalf("waiter grant = %v, %v, want a slot wait", granted, err)
	}
	if got := slotOf(t, eng, "CDT-920-WAITER"); got != queue.SlotWaiting {
		t.Fatalf("waiter slot = %s, want waiting", got)
	}

	// Halt through the machine with no slot seam: the leak shape where a wait
	// row outlives the run that queued behind it.
	if err := run.New(eng, "CDT-920-WAITER").Halt(ctx, "node-agent-2", waiterToken,
		run.ReasonOperatorHalt, "stopped by the operator"); err != nil {
		t.Fatalf("halt waiter: %v", err)
	}
	if got := stateOfRun(t, eng, "CDT-920-WAITER").Name(); got != "halted:operator_halt" {
		t.Fatalf("waiter state = %s, want halted:operator_halt", got)
	}
	if got := slotOf(t, eng, "CDT-920-WAITER"); got != queue.SlotWaiting {
		t.Fatalf("fixture slot = %s, want the leaked waiting row", got)
	}

	if _, err := c.TakeoverScan(ctx); err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := slotOf(t, eng, "CDT-920-WAITER"); got != queue.SlotReleased {
		t.Fatalf("slot after sweep = %s, want released", got)
	}
	if got := stateOfRun(t, eng, "CDT-920-WAITER").Name(); got != "halted:operator_halt" {
		t.Fatalf("state after sweep = %s, want halted:operator_halt", got)
	}
}
