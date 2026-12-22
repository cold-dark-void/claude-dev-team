package agent

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-892 AC3 coalescing proofs (SPEC-062 ### CDT-892 AC3).
//
// The supervision loop used to journal the run's liveness as fast as it read
// it — one `run_progress` row per output second, one `heartbeat` row per beat.
// The fix keeps the reading in memory and writes the rows at a coalesced
// cadence, while the lease beat keeps its per-tick liveness. These proofs run
// an injected clock and count the rows the coalesced loop lands: the cadence
// holds, the lease beat is untouched, the quiet/active flip interrupts, and the
// coalesced rows never outrun the in-memory reading.

func TestCDT892CadenceBounds(t *testing.T) {
	// progressRowCadence: 60 s, the run's own no-progress half-bound when that
	// is shorter, floored at the heartbeat floor.
	if got := progressRowCadence(0); got != progressRowBound {
		t.Errorf("progressRowCadence(0) = %s, want the %s bound", got, progressRowBound)
	}
	if got := progressRowCadence(40); got != 20*time.Second {
		t.Errorf("progressRowCadence(40) = %s, want the half-bound 20s", got)
	}
	if got := progressRowCadence(1); got != heartbeatFloor {
		t.Errorf("progressRowCadence(1) = %s, want the %s floor", got, heartbeatFloor)
	}
	// heartbeatRowCadence: min(60 s, stallLimit/2), floored.
	if got := heartbeatRowCadence(3600 * time.Second); got != heartbeatRowBound {
		t.Errorf("heartbeatRowCadence(3600s) = %s, want the %s bound", got, heartbeatRowBound)
	}
	if got := heartbeatRowCadence(60 * time.Second); got != 30*time.Second {
		t.Errorf("heartbeatRowCadence(60s) = %s, want stallLimit/2 = 30s", got)
	}
	if got := heartbeatRowCadence(100 * time.Millisecond); got != heartbeatFloor {
		t.Errorf("heartbeatRowCadence(100ms) = %s, want the %s floor", got, heartbeatFloor)
	}
}

// The liveRun row-due rule on an injected clock: the first row, a row every
// cadence, no row in between, and an immediate row at a quiet/active flip.
func TestCDT892LiveRunRowCadence(t *testing.T) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cadence := 60 * time.Second
	l := &liveRun{}

	// Tick 0: nothing journaled yet, a row is due.
	if !l.progressRowDue(cadence, base, false) {
		t.Fatal("the first progress tick is due")
	}
	l.noteProgressRow("2026-12-22T12:00:00Z", base)

	// A tick inside the cadence, no flip: no row.
	if l.progressRowDue(cadence, base.Add(30*time.Second), false) {
		t.Error("a tick inside the cadence with no flip is not due")
	}
	// The cadence boundary: due.
	if !l.progressRowDue(cadence, base.Add(cadence), false) {
		t.Error("a tick at the cadence is due")
	}
	l.noteProgressRow("2026-12-22T12:01:00Z", base.Add(cadence))
	// A flip inside the cadence: due immediately.
	if !l.progressRowDue(cadence, base.Add(70*time.Second), true) {
		t.Error("a quiet/active flip is due immediately, inside the cadence")
	}

	// Heartbeat: the loop's first beat always journals, then the cadence.
	l2 := &liveRun{}
	if !l2.heartbeatRowDue(30*time.Second, base) {
		t.Error("the first heartbeat is due")
	}
	l2.noteHeartbeatRow(base)
	if l2.heartbeatRowDue(30*time.Second, base.Add(15*time.Second)) {
		t.Error("a heartbeat inside the cadence is not due")
	}
	if !l2.heartbeatRowDue(30*time.Second, base.Add(30*time.Second)) {
		t.Error("a heartbeat at the cadence is due")
	}
}

// clockCapture is a runner stdout sink whose output stamp follows an injected
// clock, so a coalescing proof drives the reading's instants directly. Native
// reads it through LastOutputTS (the capturedProgress seam).
type clockCapture struct{ clk func() time.Time }

func (c clockCapture) Write(p []byte) (int, error) { return len(p), nil }

func (c clockCapture) LastOutputTS() string {
	if c.clk == nil {
		return ""
	}
	return journal.FormatTS(c.clk().UTC())
}

// newestStampOfKind answers the newest ts among one run's rows of a kind.
func newestStampOfKind(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) time.Time {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var newest time.Time
	for _, r := range rows {
		if r.Kind != kind {
			continue
		}
		ts, err := journal.ParseTS(r.TS)
		if err == nil && ts.After(newest) {
			newest = ts
		}
	}
	return newest
}

// journalProgress coalesces new `run_progress` rows to the cadence over an
// injected clock while the capture advances every tick.
func TestCDT892JournalProgressCoalesces(t *testing.T) {
	eng := newEngine(t)
	ctx := context.Background()
	runID := "CDT-892-prog"
	clk := time.Now().UTC()
	clkFn := func() time.Time { return clk }
	sink := clockCapture{clk: clkFn}
	a := &Agent{Runner: Native{Stdout: sink, Stderr: io.Discard}, Now: clkFn}
	owner := a.owner()
	m := run.New(eng, runID)
	m.Now = clkFn
	token, err := m.Claim(ctx, owner, runID, "ticket", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer ClearLiveStamps(runID)

	epoch := a.registerRunner(runID, Native{Stdout: sink, Stderr: io.Discard})
	defer a.releaseRunner(runID, epoch)

	live := &liveRun{}
	journaled := ""
	const ticks = 300 // 300 s at one second per tick
	for i := 0; i < ticks; i++ {
		journaled = a.journalProgress(ctx, m, token, runID, journaled, live, progressRowBound)
		clk = clk.Add(time.Second)
	}

	got := rowsByKind(t, eng, runID, journal.KindRunProgress)
	// 300 s at the 60 s bound: the first row plus one per cadence boundary.
	want := 1 + (ticks-1)/60
	if got != want {
		t.Errorf("run_progress rows = %d over %d advancing ticks at the 60s bound, "+
			"want %d (the first plus one per boundary)", got, ticks, want)
	}
}

// stepCapture is a runner stdout sink whose output stamp the test sets by hand:
// the shape a proof drives when it must stop the stream, resume it, and name the
// second-precise stamp the journal's capture reports.
type stepCapture struct{ ts string }

func (c *stepCapture) Write(p []byte) (int, error) { return len(p), nil }

func (c *stepCapture) LastOutputTS() string { return c.ts }

// coalesceRun is one supervised run on an injected clock with a hand-set capture
// stamp: the fixture the second-precision cadence proofs drive.
type coalesceRun struct {
	t         *testing.T
	a         *Agent
	m         *run.Machine
	token     int64
	runID     string
	live      *liveRun
	cap       *stepCapture
	ctx       context.Context
	now       time.Time
	journaled string
}

func newCoalesceRun(t *testing.T, eng *journal.Engine, runID string, base time.Time) *coalesceRun {
	t.Helper()
	r := &coalesceRun{t: t, runID: runID, ctx: context.Background(), now: base,
		live: &liveRun{}, cap: &stepCapture{}}
	clk := func() time.Time { return r.now }
	r.a = &Agent{Runner: Native{Stdout: r.cap, Stderr: io.Discard}, Now: clk}
	r.m = run.New(eng, runID)
	r.m.Now = clk
	token, err := r.m.Claim(r.ctx, r.a.owner(), runID, "ticket", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := r.m.Start(r.ctx, r.a.owner(), token, "sonnet"); err != nil {
		t.Fatalf("start: %v", err)
	}
	r.token = token
	t.Cleanup(func() { ClearLiveStamps(runID) })
	epoch := r.a.registerRunner(runID, Native{Stdout: r.cap, Stderr: io.Discard})
	t.Cleanup(func() { r.a.releaseRunner(runID, epoch) })
	return r
}

// tick runs one poll leg of the supervision loop at the instant `at` with the
// capture reporting `stamp`.
func (r *coalesceRun) tick(stamp string, at time.Time, cadence time.Duration) {
	r.t.Helper()
	r.now = at
	r.cap.ts = stamp
	r.journaled = r.a.journalProgress(r.ctx, r.m, r.token, r.runID, r.journaled, r.live, cadence)
}

// progressRow is one `run_progress` row: the instant it landed and the output
// stamp it carries.
type progressRow struct {
	at       string
	outputTS string
}

// coalescedProgressRows answers one run's `run_progress` rows in journal order.
func coalescedProgressRows(t *testing.T, eng *journal.Engine, runID string) []progressRow {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []progressRow
	for _, r := range rows {
		if r.Kind != journal.KindRunProgress {
			continue
		}
		var p journal.ProgressPayload
		if err := json.Unmarshal(r.Payload, &p); err != nil {
			t.Fatalf("seq %d: decode run_progress: %v", r.Seq, err)
		}
		out = append(out, progressRow{at: r.TS, outputTS: p.LastOutputTS})
	}
	return out
}

// AC3 (round 2): the capture is second-precise (journal.StampResolution) while
// the poll runs every 100 ms, so ten ticks share one stamp. A repeated stamp is
// not a change of reading — the quiet/active state stands and no row is due — so
// 300 s of 100 ms polling lands one `run_progress` row per cadence, not one per
// second boundary.
func TestCDT892SecondPrecisionStampsKeepTheCadence(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-892-sec"
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	r := newCoalesceRun(t, eng, runID, base)

	const ticks = 3001 // 0 … 300.0 s at the loop's 100 ms poll
	for i := 0; i < ticks; i++ {
		at := base.Add(time.Duration(i) * 100 * time.Millisecond)
		r.tick(journal.FormatTS(at), at, progressRowBound)
	}

	got := rowsByKind(t, eng, runID, journal.KindRunProgress)
	// The first row plus one per 60 s boundary over 300 s. Reading the stamp as
	// "changed since the last poll" lands a row per second boundary instead: 301.
	const cadenceTicks = int(progressRowBound / (100 * time.Millisecond))
	want := 1 + (ticks-1)/cadenceTicks
	if got != want {
		t.Errorf("run_progress rows = %d over %d ticks (300 s at the 100 ms poll, a "+
			"second-precise stamp advancing every second) at the 60s cadence, want %d: a stamp "+
			"repeated inside one second must not flip the quiet/active reading", got, ticks, want)
	}
}

// AC3 (round 2): the coalescing still interrupts on a genuine flip. The stream
// advances to t=10 s, stands quiet to t=90 s, then resumes. The cadence row at
// t=60 s carries the last stamp, the quiet tick at t=70 s writes nothing new (it
// journaled that stamp already), and the resume lands its row at t=90 s — 30 s
// before the cadence boundary at t=120 s would have.
func TestCDT892RealFlipInterruptsTheCadence(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-892-flip"
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	r := newCoalesceRun(t, eng, runID, base)

	const ticks = 1001 // 0 … 100.0 s at the 100 ms poll
	for i := 0; i < ticks; i++ {
		at := base.Add(time.Duration(i) * 100 * time.Millisecond)
		var stamp time.Time
		switch {
		case i <= 100: // t ≤ 10 s: the stream advances one second per second
			stamp = base.Add(time.Duration(i/10) * time.Second)
		case i < 900: // the stream stands quiet
			stamp = base.Add(10 * time.Second)
		default: // t ≥ 90 s: the stream resumes
			stamp = base.Add(90*time.Second + time.Duration((i-900)/10)*time.Second)
		}
		r.tick(journal.FormatTS(stamp), at, progressRowBound)
	}

	got := coalescedProgressRows(t, eng, runID)
	want := []progressRow{
		// The loop's first row, at t=0, carrying the first stamp.
		{at: journal.FormatTS(base), outputTS: journal.FormatTS(base)},
		// The cadence row at t=60 s carries the last stamp the stream reached.
		{at: journal.FormatTS(base.Add(60 * time.Second)),
			outputTS: journal.FormatTS(base.Add(10 * time.Second))},
		// The resume flip at t=90 s lands at once, 30 s before the cadence
		// boundary at t=120 s.
		{at: journal.FormatTS(base.Add(90 * time.Second)),
			outputTS: journal.FormatTS(base.Add(90 * time.Second))},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("run_progress rows = %+v, want %+v: the cadence row carries the last stamp, "+
			"the quiet tick writes no duplicate, and the flip interrupts the cadence", got, want)
	}
}

// beatRun keeps the lease live every beat and journals the `heartbeat` row at
// its cadence: the lease stamp advances on every beat (the Beat seam, no row),
// the row lands on the loop's first beat and at the cadence.
func TestCDT892BeatRunKeepsLeaseCoalescesHeartbeat(t *testing.T) {
	eng := newEngine(t)
	ctx := context.Background()
	runID := "CDT-892-hb"
	clk := time.Now().UTC()
	clkFn := func() time.Time { return clk }
	a := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard}, Now: clkFn}
	owner := a.owner()
	m := run.New(eng, runID)
	m.Now = clkFn
	token, err := m.Claim(ctx, owner, runID, "ticket", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer ClearLiveStamps(runID)

	live := &liveRun{}
	const ticks = 300 // 300 s at one second per beat
	cadence := heartbeatRowCadence(3600 * time.Second)
	for i := 0; i < ticks; i++ {
		if err := a.beatRun(ctx, m, token, runID, live, cadence); err != nil {
			t.Fatalf("beat %d: %v", i, err)
		}
		clk = clk.Add(time.Second)
	}

	rows := rowsByKind(t, eng, runID, journal.KindHeartbeat)
	// The loop's first beat journals one, then one per cadence boundary. 300 s
	// at the 60 s bound is 1 + 4 = 5, never 300.
	want := 1 + (ticks-1)/60
	if rows != want {
		t.Errorf("heartbeat rows = %d over %d beats at the 60s cadence, want %d",
			rows, ticks, want)
	}

	// The lease beat is untouched by the coalescing: the lease stamp advances on
	// every beat through the Beat seam, so it stands past the newest heartbeat
	// row the journal carries — the proof the per-tick liveness kept running.
	lease, err := m.ReadLease(ctx)
	if err != nil {
		t.Fatalf("read lease: %v", err)
	}
	leaseBeat, err := journal.ParseTS(lease.LastHeartbeatTS)
	if err != nil {
		t.Fatalf("lease stamp %q: %v", lease.LastHeartbeatTS, err)
	}
	newestRow := newestStampOfKind(t, eng, runID, journal.KindHeartbeat)
	if !leaseBeat.After(newestRow) {
		t.Errorf("lease heartbeat = %s, want it past the newest heartbeat row %s: the "+
			"lease beat keeps its per-tick cadence through Beat, the row does not",
			leaseBeat, newestRow)
	}
}

// The in-memory stamps the supervisor publishes are what every reading judges:
// a run whose journaled row is stale (coalesced) reads live through the pair.
func TestCDT892PublishedStampsTrackTheReading(t *testing.T) {
	runID := "CDT-892-stamps"
	defer ClearLiveStamps(runID)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	live := &liveRun{capTS: "2026-12-22T11:59:00Z", hbTS: "2026-12-22T11:59:30Z"}
	got := live.publish(runID, now)
	if got.ProgressTS != "2026-12-22T11:59:00Z" || got.HeartbeatTS != "2026-12-22T11:59:30Z" {
		t.Errorf("published = %+v, want the in-memory pair", got)
	}
	if s, ok := LiveStampsAt(runID, now); !ok {
		_ = s
		t.Error("a publication at now is fresh")
	}
	if _, ok := LiveStampsAt(runID, now.Add(LiveStampWindow+time.Second)); ok {
		t.Error("a publication past the window is stale: the rows are the reading")
	}
	ClearLiveStamps(runID)
	if _, ok := LiveStampsAt(runID, now); ok {
		t.Error("a cleared publication answers no stamps")
	}
}

// rowSnapshot is every row the journal carries, keyed by seq — the record AC3
// forbids coalescing from touching: "Coalescing applies to new rows only; existing
// journal rows are neither deleted nor rewritten."
type rowSnapshot struct {
	seq     int64
	runID   string
	kind    journal.Kind
	ts      string
	payload string
	key     string
}

func snapshotRows(t *testing.T, eng *journal.Engine) map[int64]rowSnapshot {
	t.Helper()
	rows, err := eng.AllEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[int64]rowSnapshot, len(rows))
	for _, r := range rows {
		out[r.Seq] = rowSnapshot{seq: r.Seq, runID: r.RunID, kind: r.Kind, ts: r.TS,
			payload: string(r.Payload), key: r.IdempotencyKey}
	}
	return out
}

// AC3: the coalesced loop writes new rows and nothing else. Every row that stood
// before the coalescing ticks is byte-identical after them — same seq, kind,
// timestamp, payload, and idempotency key — and no row is gone.
func TestCDT892CoalescingLeavesExistingRowsUntouched(t *testing.T) {
	eng := newEngine(t)
	ctx := context.Background()
	runID := "CDT-892-untouched"
	clk := time.Now().UTC()
	clkFn := func() time.Time { return clk }
	sink := clockCapture{clk: clkFn}
	a := &Agent{Runner: Native{Stdout: sink, Stderr: io.Discard}, Now: clkFn}
	owner := a.owner()
	m := run.New(eng, runID)
	m.Now = clkFn
	token, err := m.Claim(ctx, owner, runID, "ticket", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer ClearLiveStamps(runID)
	epoch := a.registerRunner(runID, Native{Stdout: sink, Stderr: io.Discard})
	defer a.releaseRunner(runID, epoch)

	live := &liveRun{}
	journaled := ""
	for i := 0; i < 90; i++ {
		journaled = a.journalProgress(ctx, m, token, runID, journaled, live, progressRowBound)
		if err := a.beatRun(ctx, m, token, runID, live, heartbeatRowBound); err != nil {
			t.Fatalf("beat %d: %v", i, err)
		}
		clk = clk.Add(time.Second)
	}
	before := snapshotRows(t, eng)
	if len(before) == 0 {
		t.Fatal("the journal carries no row: the fixture wrote nothing")
	}

	for i := 0; i < 600; i++ {
		journaled = a.journalProgress(ctx, m, token, runID, journaled, live, progressRowBound)
		if err := a.beatRun(ctx, m, token, runID, live, heartbeatRowBound); err != nil {
			t.Fatalf("beat %d: %v", i, err)
		}
		clk = clk.Add(time.Second)
	}
	after := snapshotRows(t, eng)

	for seq, row := range before {
		got, ok := after[seq]
		if !ok {
			t.Fatalf("seq %d (%s at %s) is gone after %d coalescing ticks: AC3 forbids a "+
				"coalesced loop from deleting a row", seq, row.kind, row.ts, 600)
		}
		if got != row {
			t.Errorf("seq %d was rewritten by the coalescing: %s at %s payload %s key %q → "+
				"%s at %s payload %s key %q", seq, row.kind, row.ts, row.payload, row.key,
				got.kind, got.ts, got.payload, got.key)
		}
	}
	if len(after) <= len(before) {
		t.Errorf("the journal carries %d rows after 600 coalesced ticks, %d before: the loop "+
			"wrote nothing new, so the cadence proof above measures no write", len(after), len(before))
	}
}
