package chief

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The board-cache tests (SPEC-044 ### CDT-822 AC7): the served rows equal
// the fold the cache replaced, a row appended after one read stands in the
// next one, a regressed journal seq falls back to the full read, and a
// loaded journal serves inside the board's latency bound.

// seedBoardRow appends one run's claim, start, and heartbeat rows, so a run
// reads running on the board.
func seedBoardRow(t *testing.T, eng *journal.Engine, runID, ticket string) {
	t.Helper()
	seedBoardEvent(t, eng, runID, journal.KindRunClaimed,
		journal.ClaimPayload{Owner: "node-agent-1", Token: 1, Ticket: ticket,
			Workflow: "ticket", Model: "sonnet"})
	seedBoardEvent(t, eng, runID, journal.KindRunStarted,
		journal.StartPayload{StallLimitS: 3600})
	seedBoardEvent(t, eng, runID, journal.KindHeartbeat,
		journal.HeartbeatPayload{Owner: "node-agent-1", Token: 1})
}

// seedBoardEvent appends one journal row through the engine — the same
// append-only write path the runs ride.
func seedBoardEvent(t *testing.T, eng *journal.Engine, runID string,
	kind journal.Kind, payload any) {
	t.Helper()
	ev, err := journal.NewEvent(runID, kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(context.Background(), ev); err != nil {
		t.Fatalf("append %s %s: %v", runID, kind, err)
	}
}

// fullBoardRows computes the board the cache replaced: the full read over
// the journal, with the live-work fold — the reference the served rows
// must equal.
func fullBoardRows(t *testing.T, c *Chief) []RunStatus {
	t.Helper()
	ctx := context.Background()
	ids, err := c.runIDsFull(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]RunStatus, 0, len(ids))
	for _, id := range ids {
		rs, err := c.statusFull(ctx, id, slots, backfillOn, c.ackedKeys())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rs)
	}
	c.foldLiveWork(out, c.now())
	return out
}

// seedTestBoard seeds four runs in the states the board folds: a running
// run with a premise and budget caps, a halted one, a completed one, a
// failed one, and a second attempt of the halted ticket.
func seedTestBoard(t *testing.T, eng *journal.Engine) {
	t.Helper()
	// The running run carries the budget caps its run_started row journals
	// (SPEC-046 M9) and the premise its agent.premise rows carry.
	seedBoardEvent(t, eng, "CDT-822", journal.KindRunClaimed,
		journal.ClaimPayload{Owner: "node-agent-1", Token: 1, Ticket: "CDT-822",
			Workflow: "ticket", Model: "sonnet"})
	seedBoardEvent(t, eng, "CDT-822", journal.KindRunStarted,
		journal.StartPayload{StallLimitS: 3600, WallclockCapS: 1800,
			IterationCapS: 5})
	seedBoardEvent(t, eng, "CDT-822", journal.KindHeartbeat,
		journal.HeartbeatPayload{Owner: "node-agent-1", Token: 1})
	appendSeededEffect(t, eng, "CDT-822", agent.EffectPremise,
		map[string]any{"premise": "the board is slow"}, "cdt822-premise")
	seedBoardRow(t, eng, "CDT-823", "CDT-823")
	seedBoardEvent(t, eng, "CDT-823", journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonStalled, RetryBudget: 2,
			RetryRemaining: 2})
	seedBoardRow(t, eng, "CDT-824", "CDT-824")
	seedBoardEvent(t, eng, "CDT-824", journal.KindRunCompleted,
		journal.CompletePayload{})
	seedBoardRow(t, eng, "CDT-825", "CDT-825")
	seedBoardEvent(t, eng, "CDT-825", journal.KindRunFailed,
		journal.FailPayload{Reason: "budget_exhausted"})
	seedBoardRow(t, eng, "CDT-823-r2", "CDT-823")
}

// AC7: the rows the cache serves equal the rows the full read answers —
// every state, field, and live-work flag, and the detail fields too.
func TestTheBoardCacheServesTheRowsTheFullReadAnswers(t *testing.T) {
	eng := newEngine(t)
	seedTestBoard(t, eng)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	// Pin the board's clock: the journal's rows are stamped at generation time,
	// so on the real clock a served read and the full-fold read can fall on
	// opposite sides of a running run's no-progress bound, flipping the quiet
	// reading between the two. A fixed clock judges both reads at one instant.
	boardClock := time.Now().UTC()
	c.Now = func() time.Time { return boardClock }

	ctx := context.Background()
	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	want := fullBoardRows(t, c)
	if len(served) != len(want) {
		t.Fatalf("served %d rows, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("row %d = %+v, want %+v", i, served[i], want[i])
		}
	}

	// The served rows are stable: a read over a warm cache answers the same
	// rows the first read served.
	again, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	for i := range want {
		if !reflect.DeepEqual(again[i], want[i]) {
			t.Errorf("second read row %d = %+v, want %+v", i, again[i], want[i])
		}
	}

	// The detail fields ride the same cache: the premise, the caps, and the
	// title fold the run's rows carry.
	details, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("details: %v", err)
	}
	var row RunDetail
	for _, d := range details {
		if d.RunID == "CDT-822" {
			row = d
		}
	}
	if row.Premise != "the board is slow" {
		t.Errorf("premise = %q, want the journal's premise", row.Premise)
	}
	if row.WallclockCapS != 1800 || row.IterationCapS != 5 {
		t.Errorf("caps = %d/%d, want 1800/5", row.WallclockCapS, row.IterationCapS)
	}
	events, err := eng.Events(ctx, "CDT-822")
	if err != nil {
		t.Fatal(err)
	}
	wallclock, iteration := capsFromJournal(events)
	if row.WallclockCapS != wallclock || row.IterationCapS != iteration {
		t.Errorf("caps %d/%d disagree with the full fold %d/%d",
			row.WallclockCapS, row.IterationCapS, wallclock, iteration)
	}
}

// AC7: a halt appended after one board read stands in the next one — the
// freshness bound is one poll.
func TestAHaltAppendedAfterOneBoardReadStandsInTheNextRead(t *testing.T) {
	eng := newEngine(t)
	seedTestBoard(t, eng)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("first read: %v", err)
	}
	seedBoardEvent(t, eng, "CDT-822", journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonOperatorHalt, RetryBudget: 2,
			RetryRemaining: 2})

	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	for _, rs := range served {
		if rs.RunID != "CDT-822" {
			continue
		}
		if rs.Halt == nil || rs.Halt.Reason != run.ReasonOperatorHalt {
			t.Fatalf("CDT-822 = %s halt %+v, want the halt the read after the cache was warm served", rs.State, rs.Halt)
		}
	}
}

// AC7: a run_completed appended after one board read resolves the halt it
// follows in the next one — the R2 reading folds the tail too.
func TestACompletionAppendedAfterOneBoardReadResolvesTheHalt(t *testing.T) {
	eng := newEngine(t)
	seedTestBoard(t, eng)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("first read: %v", err)
	}
	seedBoardRow(t, eng, "CDT-823-r3", "CDT-823")
	seedBoardEvent(t, eng, "CDT-823-r3", journal.KindRunCompleted,
		journal.CompletePayload{})

	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	for _, rs := range served {
		if rs.RunID != "CDT-823" {
			continue
		}
		if rs.SupersededBy != "CDT-823-r3" || rs.ResolvedBy != "CDT-823-r3" {
			t.Fatalf("CDT-823 superseded by %q resolved by %q, want the completion the read after the cache was warm served",
				rs.SupersededBy, rs.ResolvedBy)
		}
	}
}

// AC7 (SPEC-054 CDT-838's shape, v2.9.56): a run_suspended row appended after
// one board read stands in the next — the tail fold replays the park onto the
// cached state, so a parked run reads suspended with its own record, and the
// served rows stay the full fold's rows.
func TestASuspendedRunStandsInTheNextBoardRead(t *testing.T) {
	eng := newEngine(t)
	seedBoardRow(t, eng, "CDT-834", "CDT-834")
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("first read: %v", err)
	}
	seedBoardEvent(t, eng, "CDT-834", journal.KindRunSuspended,
		journal.SuspendPayload{Detail: "suspended by the operator",
			Lost: []journal.Blocker{{Kind: journal.BlockerSubagent, Name: "ic5"}}})

	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	var row RunStatus
	for _, rs := range served {
		if rs.RunID == "CDT-834" {
			row = rs
		}
	}
	if row.State != "suspended" {
		t.Fatalf("CDT-834 = %q, want the parked state the tail fold replays", row.State)
	}
	if row.Suspend == nil || row.Suspend.Detail == "" || len(row.Suspend.Lost) != 1 {
		t.Errorf("CDT-834 suspension = %+v, want the park's record (its detail, the item the unload ended)",
			row.Suspend)
	}
	want := fullBoardRows(t, c)
	if len(served) != len(want) {
		t.Fatalf("served %d rows, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("row %d = %+v, want the full fold's %+v", i, served[i], want[i])
		}
	}
}

// AC7: a regressed journal seq is a fresh journal under the same engine —
// the cache resets and the full read answers the journal that exists.
func TestARegressedJournalSeqResetsTheBoardCache(t *testing.T) {
	eng := newEngine(t)
	seedTestBoard(t, eng)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("first read: %v", err)
	}

	// A fresh journal: a new file, a run of its own, seqs from 1 again.
	fresh, err := journal.OpenPath(ctx, eng.Path()+"-fresh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	seedBoardRow(t, fresh, "CDT-900", "CDT-900")
	c.eng = fresh

	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("read after the swap: %v", err)
	}
	want := fullBoardRows(t, c)
	if len(served) != len(want) {
		t.Fatalf("served %d rows after the swap, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("row %d = %+v, want %+v", i, served[i], want[i])
		}
	}
	for _, rs := range served {
		if rs.RunID == "CDT-822" {
			t.Errorf("the swapped-out run still served: %+v", rs)
		}
	}
	if c.board.cursor > 0 && c.board.cursor >= 8 {
		t.Errorf("cursor = %d, want the fresh journal's seq space", c.board.cursor)
	}
}

// AC1: a loaded journal serves inside the board's latency bound — the bound
// the 107-run live board pinned, replayed here on a synthetic one.
func TestTheBoardServesALoadedJournalInsideTheLatencyBound(t *testing.T) {
	eng := newEngine(t)
	ctx := context.Background()
	for i := 0; i < 120; i++ {
		runID := fmt.Sprintf("CDT-822-%03d", i)
		seedBoardRow(t, eng, runID, runID)
		for j := 0; j < 85; j++ {
			seedBoardEvent(t, eng, runID, journal.KindHeartbeat,
				journal.HeartbeatPayload{Owner: "node-agent-1", Token: 1})
		}
	}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	// The served rows equal the full read's rows — the cache serves a loaded
	// board without moving an answer.
	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("cold read: %v", err)
	}
	want := fullBoardRows(t, c)
	if len(served) != len(want) {
		t.Fatalf("served %d rows, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("row %d = %+v, want %+v", i, served[i], want[i])
		}
	}

	// The warm read is the one the board serves on every poll: the whole
	// read is the tail appended since the last serve.
	start := time.Now()
	warm, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("warm read: %v", err)
	}
	elapsed := time.Since(start)
	if len(warm) != len(want) {
		t.Fatalf("warm read served %d rows, want %d", len(warm), len(want))
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("warm read took %s, want under the 500 ms board bound", elapsed)
	}
}

// AC7: the cache never widens an answer — a slot the queue holds rides the
// serve-time reading over the served set, as the full read answered it.
func TestTheBoardCacheKeepsTheQueueReadingAtServeTime(t *testing.T) {
	eng := newEngine(t)
	seedTestBoard(t, eng)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})

	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("first read: %v", err)
	}
	// A new run whose runner waits on the model cap: the run appended after
	// the read stands in the next one, and its queue state is the serve-time
	// reading over the served set, never a cached answer.
	m := run.New(eng, "CDT-826")
	token, err := m.Claim(ctx, "node-agent-2", "CDT-826", "ticket", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "node-agent-2", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	writeModelMap(t, mroot, `{"version":1,"concurrency":2,"model_slots":{"sonnet":1}}`)
	// A first runner holds the one sonnet slot the map allows.
	m0 := run.New(eng, "CDT-827")
	token0, err := m0.Claim(ctx, "node-agent-2", "CDT-827", "ticket", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m0.Start(ctx, "node-agent-2", token0, "sonnet"); err != nil {
		t.Fatal(err)
	}
	held, err := c.Queue.Grant(ctx, "node-agent-2", token0,
		queue.Request{RunID: "CDT-827", Runner: "node-agent-2",
			Model: "sonnet", Host: "grok"})
	if err != nil || !held {
		t.Fatalf("holder grant: granted=%v err=%v, want a hold", held, err)
	}
	granted, err := c.Queue.Grant(ctx, "node-agent-2", token,
		queue.Request{RunID: "CDT-826", Runner: "node-agent-2",
			Model: "sonnet", Host: "grok"})
	if err != nil || granted {
		t.Fatalf("grant: granted=%v err=%v, want a wait", granted, err)
	}
	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	for _, rs := range served {
		switch rs.RunID {
		case "CDT-827":
			if rs.Slot != queue.SlotHeld {
				t.Errorf("CDT-827 slot = %q, want held", rs.Slot)
			}
		case "CDT-826":
			if rs.Slot != queue.SlotWaiting || rs.State != "running" {
				t.Fatalf("CDT-826 = %s slot %q, want the waiting run the serve read",
					rs.State, rs.Slot)
			}
		}
	}
}
