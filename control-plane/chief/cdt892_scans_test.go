package chief

import (
	"context"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-892 watch-scan read-count proofs (SPEC-062 ### CDT-892 AC1/AC4).
//
// The 2026-12-21 incident burned its CPU between requests as well as inside
// them: every watch tick re-folded every running run's whole journal — the
// idle-turn scan read each running run's rows for its host and session id, the
// ladders read every run's state, and the takeover pass read state and lease for
// every run. AC4's rule covers them all: a watch scan over the warm model
// decodes 0 rows and writes none.

// cdt892ScanIncident is the scan shape: 48 runs, 3 active, three deep
// progress-heavy runs at AC1's row bound, and no halted run — a journal every
// watch pass reads and answers with no finding, so the pass writes nothing and
// any decoded row is the model being bypassed, not a tail adoption.
var cdt892ScanIncident = incidentJournal{
	Runs: 48, BigRuns: 3, BigEvents: cdt892AC1HeavyRow, BaseEvents: 300,
	Active: 3, Halts: 0,
}

// journalMaxSeq reads the seq high-water of an engine outside the harness.
func journalMaxSeq(t *testing.T, eng *journal.Engine) int64 {
	t.Helper()
	max, err := journal.MaxSeq(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	return max
}

// seedActiveLeases lands the lease row of every running run, the row a live
// supervisor holds. The generator writes the run's rows directly, so its active
// runs carry no lease row and the takeover pass selects them (a running run with
// no lease is a run with no owner); a resident supervisor's run carries one, and
// the pass leaves it alone. The lease is seeded through the machine, so it
// carries the fresh heartbeat and the wide window the supervisor's run has.
func seedActiveLeases(t *testing.T, eng *journal.Engine, ids []string) {
	t.Helper()
	ctx := context.Background()
	for _, id := range ids {
		if _, err := run.New(eng, id).Claim(ctx, "node-agent-1", id, "ticket", "sonnet"); err != nil {
			t.Fatalf("seed the lease of %s: %v", id, err)
		}
	}
}

// AC1/AC4: every watch pass over the warm model decodes 0 journal rows and
// appends none. The idle-turn scan is AC4's watch-scan arm: its session reading
// takes the run's host and session id off the board entry, never out of the
// run's rows.
func TestCDT892WatchScansReadNoRows(t *testing.T) {
	eng, counts := cdt892JournalSourceStall(t, cdt892ScanIncident, cdt892AC1Stall)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "scans"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	// The model server answers up: the outage pass finds nothing, so it writes
	// no `waiting_model` row and the pass below measures a read, not the write
	// path's own in-transaction replay.
	c.ModelProbe = func(context.Context, string) ModelAnswer {
		return ModelAnswer{Up: true, Detail: "the probe answers up"}
	}
	ctx := context.Background()
	foldClockAt(c)

	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm board: %v", err)
	}
	if _, err := c.Checks(ctx); err != nil {
		t.Fatalf("warm checks: %v", err)
	}
	running := servedRunningIDs(t, c, ctx)
	if len(running) < cdt892ScanIncident.Active {
		t.Fatalf("the board leaves %d runs running, want %d",
			len(running), cdt892ScanIncident.Active)
	}
	seedActiveLeases(t, eng, running)
	// The seeded lease rows are the tail the next pass adopts: one pass folds
	// them, and the measured passes start from the warm model.
	if _, err := c.Checks(ctx); err != nil {
		t.Fatalf("warm after the leases: %v", err)
	}
	seqBefore := journalMaxSeq(t, eng)

	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"ScanIdleTurns", func() { _, _ = c.ScanIdleTurns(ctx) }},
		{"ScanRunners", func() { _, _ = c.ScanRunners(ctx) }},
		{"TakeoverScan", func() { _, _ = c.TakeoverScan(ctx) }},
		{"ScanCardProvenance", func() { _, _ = c.ScanCardProvenance(ctx) }},
		{"RunIdleTurnLadder", func() { _, _ = c.RunIdleTurnLadder(ctx) }},
		{"ScanHandshakes", func() { _, _ = c.ScanHandshakes(ctx) }},
		{"ScanModelOutage", func() { _, _ = c.ScanModelOutage(ctx) }},
		{"ScanTurnErrors", func() { _, _ = c.ScanTurnErrors(ctx) }},
		{"ScanHalts", func() { _, _ = c.ScanHalts(ctx) }},
		{"Checks", func() { _, _ = c.Checks(ctx) }},
	} {
		rows := readRows(t, eng, tc.fn)
		t.Logf("warm %s decoded %d rows: %v", tc.name, rows.total, rows.byRun)
		if rows.total != 0 {
			t.Errorf("warm %s decoded %d journal rows: %v — SPEC-062 AC4: a watch pass "+
				"over the warm model reads the seq check and the tail appended since the "+
				"last fold, never a run's rows", tc.name, rows.total, rows.byRun)
		}
	}

	// A full watch pass: the loop chiefd runs, not the parts. Two ticks, then
	// the ctx closes it.
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var watchRows decodedRows
	go func() {
		defer close(done)
		watchRows = readRows(t, eng, func() { c.Watch(watchCtx, 20*time.Millisecond) })
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()
	<-done
	t.Logf("watch pass decoded %d rows: %v", watchRows.total, watchRows.byRun)
	if watchRows.total != 0 {
		t.Errorf("the watch pass decoded %d journal rows: %v — SPEC-062 AC4",
			watchRows.total, watchRows.byRun)
	}

	// The scan's own writes: a pass that finds nothing appends nothing, so the
	// seq high-water stands and the read count is not a tail adoption.
	if seqAfter := journalMaxSeq(t, eng); seqAfter != seqBefore {
		t.Errorf("the passes moved the seq high-water %d → %d (%d events generated): a pass "+
			"that found nothing wrote a row", seqBefore, seqAfter, counts.Events)
	}
}

// pollMachines is one run.Machine per running run — the machine a resident
// supervisor polls every 100 ms.
func pollMachines(t *testing.T, eng *journal.Engine, ids []string) []*run.Machine {
	t.Helper()
	machines := make([]*run.Machine, 0, len(ids))
	for _, id := range ids {
		machines = append(machines, run.New(eng, id))
	}
	return machines
}

// pollTicks is the supervisor's poll loop: n ticks over one machine per run, the
// block a read-cost proof wraps in its own seam. The tick is the machine's state
// read the resident supervisor takes every agent.pollInterval.
func pollTicks(t *testing.T, machines []*run.Machine, n int) func() {
	t.Helper()
	return func() {
		for i := 0; i < n; i++ {
			for _, m := range machines {
				if _, err := m.State(context.Background()); err != nil {
					t.Errorf("poll tick: %v", err)
					return
				}
			}
		}
	}
}

// AC4: a resident supervisor's poll tick — the machine's state read a supervisor
// takes every 100 ms — costs no decode once the engine's per-run replay is warm.
func TestCDT892SupervisorPollTickReadsNoRows(t *testing.T) {
	eng, _ := cdt892JournalSource(t, cdt892ScanIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "scans"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm board: %v", err)
	}
	ids := servedRunningIDs(t, c, ctx)
	if len(ids) == 0 {
		t.Fatal("the journal leaves no run running")
	}
	machines := pollMachines(t, eng, ids)
	// The tick the model is warm against: the loop's first read of a run folds
	// its rows and caches the replay, every later tick validates that replay by
	// the run's seq. The measured window is the loop after that first read.
	pollTicks(t, machines, 1)()

	rows := readRows(t, eng, pollTicks(t, machines, 20))
	t.Logf("20 supervisor poll ticks over %d active runs decoded %d rows: %v",
		len(ids), rows.total, rows.byRun)
	if rows.total != 0 {
		t.Errorf("the supervisor poll loop decoded %d journal rows: %v — SPEC-062 AC4: the "+
			"per-run replay is cached and validated by the run's seq, so a tick that found "+
			"no new row decodes none", rows.total, rows.byRun)
	}
}
