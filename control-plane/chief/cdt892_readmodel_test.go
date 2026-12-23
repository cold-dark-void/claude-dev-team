package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-892 read-model proofs (SPEC-062 ### CDT-892 AC1, AC4).
//
// The 2026-12-21 incident served GET /v1/runs in 6.2–7.6 s because every serve
// re-folded the whole journal. SPEC-062 keeps every derived answer in memory,
// updated on every committed append (the engine commit hook) and on every
// source change (the ledger/ack/delivered memos), validated against
// journal.MaxSeq on every serve. These proofs pin the four contracts: the warm
// serve decodes 0 rows, a write made before a request stands in the very next
// serve, a regressed journal resets the model, and the served answers equal the
// full fold. The harness is the read-cost harness: its own temp record root,
// its own journal, an ephemeral loopback port — never the live journal, :8090,
// or a committed artifact.

// cdt892ReadIncident is the AC1/AC2 shape: 48+ runs, 3 active, three deep
// progress-heavy runs.
var cdt892ReadIncident = incidentJournal{
	Runs: 60, BigRuns: 3, BigEvents: 16000, BaseEvents: 1200, Active: 3, Halts: 4,
}

// cdt892IdleIncident is AC2's journal: the incident's bulk — 48+ runs, three
// deep progress-heavy runs — with no active run and no halted run of its own.
// AC2's 3 active runs are the 3 runs that proof supervises for real, and a
// halted run in the journal is a run the watch's takeover pass adopts, which
// would measure the adoption's slot-admission loop rather than the idle
// serving cost AC2 names.
var cdt892IdleIncident = incidentJournal{
	Runs: 60, BigRuns: 3, BigEvents: 16000, BaseEvents: 1200, Active: 0, Halts: 0,
}

// readRows runs fn with the read-count seam installed and answers the decoded
// rows it counted.
func readRows(t *testing.T, eng *journal.Engine, fn func()) decodedRows {
	t.Helper()
	var (
		mu    sync.Mutex
		stats []journal.ReadStat
	)
	eng.SetReadHook(func(s journal.ReadStat) {
		mu.Lock()
		stats = append(stats, s)
		mu.Unlock()
	})
	defer eng.SetReadHook(nil)
	fn()
	mu.Lock()
	defer mu.Unlock()
	return decodedRowsOf(stats)
}

// AC4: a warm serve of every read surface decodes 0 journal rows, on the AC1
// source — the read-only copy CDT892_RUN_DB names, the generated incident shape
// when it names none.
func TestCDT892WarmServesReadNoRows(t *testing.T) {
	eng, counts := cdt892JournalSource(t, cdt892ReadIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "rm"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()
	// Warm every surface unclosed: the cold fold is the read the model replaces.
	for _, warm := range []func() error{
		func() error { _, e := c.Details(ctx); return e },
		func() error { _, e := c.Runs(ctx); return e },
		func() error { _, e := c.Halts(ctx); return e },
		func() error { _, e := c.Checks(ctx); return e },
		func() error { _, e := c.Standup(ctx); return e },
	} {
		if err := warm(); err != nil {
			t.Fatalf("warm read: %v", err)
		}
	}
	ids := c.boardIDs()
	ac1FloorRows(t, len(ids), "the warm board")
	t.Logf("warm-serve journal: %d runs, %d active, %d deep (%s)",
		len(ids), counts.Active, counts.Big, cdt892SourceName())
	first := ids[0]

	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"Details", func() { _, _ = c.Details(ctx) }},
		{"Runs", func() { _, _ = c.Runs(ctx) }},
		{"Halts", func() { _, _ = c.Halts(ctx) }},
		{"Checks", func() { _, _ = c.Checks(ctx) }},
		{"Standup", func() { _, _ = c.Standup(ctx) }},
		{"Run", func() { _, _ = c.Run(ctx, first) }},
		{"Detail", func() { _, _ = c.Detail(ctx, first) }},
		{"Corrections", func() { _, _ = c.Corrections(ctx, first) }},
		{"Acknowledge", func() { _, _ = c.Acknowledge(ctx, first) }},
	} {
		rows := readRows(t, eng, tc.fn)
		t.Logf("warm %s decoded %d rows: %v", tc.name, rows.total, rows.byRun)
		if rows.total != 0 {
			t.Errorf("warm %s decoded %d journal rows: %v — SPEC-062 AC4: a warm serve "+
				"reads only the seq check and the tail appended since the last fold",
				tc.name, rows.total, rows.byRun)
		}
	}
}

// AC4: a row appended through the engine's write path (the commit hook's seam)
// stands in the very next serve, with no decode of an unchanged run.
func TestCDT892CommitHookCarriesFreshness(t *testing.T) {
	eng := newEngine(t)
	generateIncidentJournal(t, eng, gateIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "rm"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm: %v", err)
	}
	if _, err := c.Halts(ctx); err != nil {
		t.Fatalf("warm halts: %v", err)
	}

	changed := incidentRunID(0) // an active run: the halt is a legal row
	appendRunEvent(t, eng, changed, journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonOperatorHalt, Detail: "stopped",
			RetryBudget: 2, RetryRemaining: 2})

	rows := readRows(t, eng, func() {
		halts, err := c.Halts(ctx)
		if err != nil {
			t.Fatalf("halts: %v", err)
		}
		if !hasHalt(halts, changed) {
			t.Errorf("the halt appended before this read did not stand in it: %v", halts)
		}
	})
	for runID, n := range rows.byRun {
		if runID != changed {
			t.Errorf("the read decoded unchanged run %s (%d rows)", runID, n)
		}
	}
}

// AC4: the acknowledgment memo invalidates on a card the record appended — a
// source change moves the answer with no stale memo.
func TestCDT892AckMemoInvalidatesOnRecordChange(t *testing.T) {
	eng := newEngine(t)
	generateIncidentJournal(t, eng, gateIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "rm"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	if _, ok := c.ackedKeysMemoized()[ackKey{RunID: "CDT-7000", Seq: 9}]; ok {
		t.Fatal("the empty record acknowledges nothing")
	}
	path, err := c.ackPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := appendJSONL(path, []ackRecord{
		{RunID: "CDT-7000", CorrectionSeq: 9, TS: journal.NowUTC()}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.ackedKeysMemoized()[ackKey{RunID: "CDT-7000", Seq: 9}]; !ok {
		t.Error("the ack memo served a stale set after the record grew — " +
			"SPEC-062 AC4: a record change moves the answer")
	}
}

// AC4: a regressed journal seq is a fresh journal under the same engine — the
// model resets and the full fold answers the journal that exists.
func TestCDT892RegressedSeqResetsTheModel(t *testing.T) {
	eng := newEngine(t)
	seedTestBoard(t, eng)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})
	ctx := context.Background()
	foldClockAt(c)
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm: %v", err)
	}
	c.rm.mu.Lock()
	c.rm.ledgers = map[string]*ledgerMemo{"x": {size: 1}}
	c.rm.mu.Unlock()

	fresh, err := journal.OpenPath(ctx, eng.Path()+"-fresh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	seedBoardRow(t, fresh, "CDT-950", "CDT-950")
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
			t.Errorf("row %d = %+v, want the full fold's %+v", i, served[i], want[i])
		}
	}
	c.rm.mu.Lock()
	nLedgers := len(c.rm.ledgers)
	c.rm.mu.Unlock()
	if nLedgers != 0 {
		t.Errorf("the regressed seq left %d ledger memos standing: SPEC-062 AC4 drops "+
			"every answer folded against the journal that is gone", nLedgers)
	}
}

// AC4: every served surface equals the full fold — the board, the detail board,
// the halts, one run's detail, the checks reading, and the stand-up report — on
// the journal the AC1 source answers: the read-only copy CDT892_RUN_DB names, or
// the generated incident shape (60 runs, 3 active, three deep) when it names
// none.
func TestCDT892ServedAnswersEqualTheFullFold(t *testing.T) {
	eng, counts := cdt892JournalSource(t, cdt892ReadIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "rm"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()
	// Pin the clock for the golden comparison: the journal's rows are stamped at
	// generation time, so a served read and the full-fold read on the real clock
	// can fall on opposite sides of a running run's no-progress bound, flipping
	// the quiet reading between the two. One clock judges both reads identically.
	foldClock := time.Now().UTC()
	c.Now = func() time.Time { return foldClock }

	served, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if _, err := c.Runs(ctx); err != nil { // warm
		t.Fatalf("Runs warm: %v", err)
	}
	ac1FloorRows(t, len(served), "the warm board")
	t.Logf("golden journal: %d runs, %d active, %d deep (source: %s)",
		len(served), counts.Active, counts.Big, cdt892SourceName())
	servedDetails, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("Details: %v", err)
	}
	halts, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("Halts: %v", err)
	}
	servedChecks, err := c.Checks(ctx)
	if err != nil {
		t.Fatalf("Checks: %v", err)
	}
	servedStandup, err := c.Standup(ctx)
	if err != nil {
		t.Fatalf("Standup: %v", err)
	}
	// One run's detail, the route GET /v1/runs/{id} serves: the row, the detail
	// fold, and the caps the run_started row journals.
	one := served[0].RunID
	servedOne, err := c.Detail(ctx, one)
	if err != nil {
		t.Fatalf("Detail %s: %v", one, err)
	}
	servedOneJSON := cdt892RouteJSON(t, c, "/v1/runs/"+one)

	want := fullBoardRows(t, c)
	if len(served) != len(want) {
		t.Fatalf("Runs served %d rows, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("Runs row %d differs:\n served %+v\n  want %+v", i, served[i], want[i])
		}
	}
	wantDetails := fullDetailRows(t, c)
	if len(servedDetails) != len(wantDetails) {
		t.Fatalf("Details served %d rows, want %d", len(servedDetails), len(wantDetails))
	}
	for i := range wantDetails {
		if !reflect.DeepEqual(servedDetails[i], wantDetails[i]) {
			t.Errorf("Details row %d differs:\n served %+v\n  want %+v",
				i, servedDetails[i], wantDetails[i])
		}
	}
	if servedOne.RunID != one {
		t.Fatalf("Detail served %s for %s", servedOne.RunID, one)
	}
	if full, ok := findDetail(wantDetails, one); !ok {
		t.Fatalf("the full-fold detail set carries no %s", one)
	} else if !reflect.DeepEqual(servedOne, full) {
		t.Errorf("Detail %s differs:\n served %+v\n  want %+v", one, servedOne, full)
	}
	fullHalts := fullHaltRows(t, c)
	if len(halts) != len(fullHalts) {
		t.Fatalf("Halts served %d, want %d", len(halts), len(fullHalts))
	}
	for i := range fullHalts {
		if halts[i] != fullHalts[i] {
			t.Errorf("halt %d = %+v, want %+v", i, halts[i], fullHalts[i])
		}
	}

	// The checks reading and the stand-up report, served warm and then answered
	// by the full fold the model replaced.
	fullFoldReset(t, c)
	wantChecks, err := c.Checks(ctx)
	if err != nil {
		t.Fatalf("Checks fold: %v", err)
	}
	if len(servedChecks) != len(wantChecks) {
		t.Fatalf("Checks served %d, want %d", len(servedChecks), len(wantChecks))
	}
	for i := range wantChecks {
		if !reflect.DeepEqual(servedChecks[i], wantChecks[i]) {
			t.Errorf("Check %d differs:\n served %+v\n  want %+v",
				i, servedChecks[i], wantChecks[i])
		}
	}
	fullFoldReset(t, c)
	wantStandup, err := c.Standup(ctx)
	if err != nil {
		t.Fatalf("Standup fold: %v", err)
	}
	if !reflect.DeepEqual(servedStandup, wantStandup) {
		t.Errorf("Standup differs:\n served %+v\n  want %+v", servedStandup, wantStandup)
	}
	// The route's own JSON for one run, against the full-fold reading of the same
	// run: one marshal, so every served field of GET /v1/runs/{id} is compared —
	// the status row, the premise, the title, the host, the caps, the corrections.
	fullFoldReset(t, c)
	fullOne, err := c.Detail(ctx, one)
	if err != nil {
		t.Fatalf("Detail fold: %v", err)
	}
	fullJSON, err := json.Marshal(fullOne)
	if err != nil {
		t.Fatal(err)
	}
	var wantOne map[string]any
	if err := json.Unmarshal(fullJSON, &wantOne); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(servedOneJSON, wantOne) {
		t.Errorf("GET /v1/runs/%s differs from the full fold:\n served %v\n  want %v",
			one, servedOneJSON, wantOne)
	}
}

// cdt892SourceName names the journal the proofs read, for the log line.
func cdt892SourceName() string {
	if src := strings.TrimSpace(os.Getenv("CDT892_RUN_DB")); src != "" {
		return "the read-only copy at " + src
	}
	return "the generated incident shape"
}

// fullFoldReset drops every cached answer so the next read is the full fold the
// read model replaced: the engine's per-run replay cache, the board cache, and
// the record memos. It is the pre-fix reader, kept as the golden reference.
func fullFoldReset(t *testing.T, c *Chief) {
	t.Helper()
	c.eng.ResetStateCache()
	c.board.mu.Lock()
	c.board.resetLocked()
	c.board.mu.Unlock()
	c.rm.mu.Lock()
	c.rm.ledgers = nil
	c.rm.ack = nil
	c.rm.delivered = nil
	c.rm.halts = nil
	c.rm.snapshots = nil
	c.rm.journalSeq = 0
	c.rm.seqKnown = false
	c.rm.mu.Unlock()
}

// cdt892RouteJSON serves one route through the chief's own handler and decodes
// the answer, so the golden proof compares what the route answers.
func cdt892RouteJSON(t *testing.T, c *Chief, path string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s answered %d, want 200: %s", path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s: decode: %v", path, err)
	}
	return out
}

// p95 is the nearest-rank p95 of the samples: the 19th of 20 ascending, the rank
// SPEC-062 AC1 names — ceil(0.95 × n), 1-based, so the bound never reads the
// maximum sample as the 95th percentile.
func p95(samples []time.Duration) time.Duration {
	s := append([]time.Duration(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	if len(s) == 0 {
		return 0
	}
	idx := (len(s)*95+99)/100 - 1
	if idx >= len(s) {
		idx = len(s) - 1
	}
	if idx < 0 {
		idx = 0
	}
	return s[idx]
}

// The rank helper is the AC1/AC6 measurement, so its own rank is pinned: 20
// samples take the 19th, not the 20th.
func TestP95IsTheNearestRank(t *testing.T) {
	samples := make([]time.Duration, 0, 20)
	for i := 1; i <= 20; i++ {
		samples = append(samples, time.Duration(i)*time.Second)
	}
	if got, want := p95(samples), 19*time.Second; got != want {
		t.Errorf("p95 of 1..20 = %s, want the 19th ascending (%s)", got, want)
	}
	if got, want := p95([]time.Duration{time.Second, 2 * time.Second}), 2*time.Second; got != want {
		t.Errorf("p95 of 2 samples = %s, want the 2nd (%s) — ceil(0.95 × 2)", got, want)
	}
	if got := p95(nil); got != 0 {
		t.Errorf("p95 of no samples = %s, want 0", got)
	}
}

// timedGet GETs path n times and returns the durations. The whole response is
// read inside the window: AC1's bound is the time to serve the report, so a
// measurement that stopped at the headers would not measure the serve.
func timedGet(t *testing.T, h *readCostHarness, path string, n int) []time.Duration {
	t.Helper()
	out := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		resp, err := http.Get(h.url + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		raw, rerr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s answered %d, want 200", path, resp.StatusCode)
		}
		if rerr != nil {
			t.Fatalf("GET %s: read the body: %v", path, rerr)
		}
		if len(raw) == 0 {
			t.Fatalf("GET %s answered an empty body", path)
		}
		out = append(out, time.Since(start))
	}
	return out
}

// AC1 + AC4: on the AC1 journal — the read-only copy CDT892_RUN_DB names, the
// generated incident shape when it names none — after one warm-up, the p95 of 20
// warm requests is under 200 ms for /v1/runs, /v1/halts, and /v1/runs/{id}.
func TestCDT892WarmReadP95Under200ms(t *testing.T) {
	h := newCDT892Harness(t, cdt892ReadIncident)
	ctx := context.Background()
	if _, err := h.chef.Runs(ctx); err != nil { // warm the board
		t.Fatalf("warm: %v", err)
	}
	one := h.chef.boardIDs()
	ac1FloorRows(t, len(one), "the board behind the p95 gate")
	detailPath := "/v1/runs/" + one[0]

	// One warm-up per series (the cold fold the model replaces), then 20 timed.
	const bound = 200 * time.Millisecond
	for _, path := range []string{"/v1/runs", "/v1/halts", detailPath} {
		h.warmGet(path) // warm-up
		samples := timedGet(t, h, path, 20)
		p := p95(samples)
		t.Logf("GET %s p95 = %s (bound %s)", path, p.Round(time.Millisecond), bound)
		if p >= bound {
			t.Errorf("GET %s p95 = %s, want under the %s bound — SPEC-062 AC1/AC4",
				path, p, bound)
		}
	}
}

// cdt892IdleSeam is AC2's resident child: the session frame, then omp's tool
// boundary every 0.2 s — the way a session taking tools streams — behind a read
// loop that never ends, so the run stays resident for the whole measured
// window. Those frames are what drive the supervisor's poll loop and its
// coalesced beatRun/journalProgress work, which is the CPU AC2 measures.
const cdt892IdleSeam = `printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
	ompBoundaryStream +
	`while IFS= read -r l || [ -n "$l" ]; do :; done`

// AC2: with the incident-shape journal's 3 active runs supervised for real —
// one resident supervisor poll loop per run over the fake host adapter, the
// child streaming its tool frames — and the Chief's watch loop running, and no
// client requests, the serving process burns under 0.10 of one core over a 5 s
// window. The loop is the shipped one (Chief.Watch on a 1 s cadence, five
// passes inside the window, tighter than the 5 s production interval), the
// supervisors are the shipped poll loops (agent.pollInterval) over real
// children, and the journal keeps the 48+ runs and 3 active runs AC1 names.
func TestCDT892IdleCPUWithResidentSupervisors(t *testing.T) {
	// The wide stall limit is the real-child seam's requirement
	// (newEngineWideStall): the supervisors' beats must not read stale on a
	// loaded runner.
	eng := newEngineWideStall(t)
	generateIncidentJournal(t, eng, cdt892IdleIncident)
	ad := &hostadapter.Adapter{Agent: &shAgent{
		A:    &agent.Agent{Runner: agent.Native{Stderr: io.Discard}},
		seam: cdt892IdleSeam}}
	c := NewWithAdapter(eng, ad, WithTickets(&fakeTickets{slug: "ac2idle"}),
		WithModelMap(&fakeModels{model: "sonnet", source: "map"}),
		WithPhone(&fakePhone{}),
		// The watch loop's operator lines go to the void: on a `go test` run
		// os.Stderr is a pipe the test framework copies in-process, so its
		// bytes would be measured as serving CPU.
		WithReport(io.Discard))
	c.StartWait = 10 * time.Second
	// The model server answers up: the outage pass finds nothing, so the watch
	// loop measures its steady-state reading cost, not a recovery ladder.
	c.ModelProbe = func(context.Context, string) ModelAnswer {
		return ModelAnswer{Up: true, Detail: "the probe answers up"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm board: %v", err)
	}
	// The generator's active runs carry no lease row, so the takeover pass
	// would re-spawn them; a run a resident supervisor owns carries one.
	seedActiveLeases(t, eng, servedRunningIDs(t, c, ctx))

	var runIDs []string
	for i := 0; i < 3; i++ {
		res, err := c.Route(ctx, RouteRequest{
			Kind: "defect", Title: "CDT-892 AC2 idle CPU", Text: "the defect premise",
			Host: hostadapter.HostOmp})
		if err != nil {
			t.Fatalf("route the %d resident run: %v", i+1, err)
		}
		runIDs = append(runIDs, res.RunID)
	}
	for _, id := range runIDs {
		t.Cleanup(func() { _, _ = c.Stop(context.Background(), id) })
		deadline := time.Now().Add(15 * time.Second)
		for !isRunning(t, eng, id) || !runReady(id) {
			if time.Now().After(deadline) {
				t.Fatalf("run %s never became a resident supervisor: running=%v ready=%v",
					id, isRunning(t, eng, id), runReady(id))
			}
			time.Sleep(25 * time.Millisecond)
		}
	}

	// The shipped watch loop, on a cadence tighter than production.
	watchCtx, stopWatch := context.WithCancel(ctx)
	go c.Watch(watchCtx, time.Second)
	defer stopWatch()

	// Warm the model over the runs, halts, checks, and standup, so the window
	// measures the steady-state reading cost.
	for _, warm := range []func() error{
		func() error { _, err := c.Runs(ctx); return err },
		func() error { _, err := c.Details(ctx); return err },
		func() error { _, err := c.Halts(ctx); return err },
		func() error { _, err := c.Checks(ctx); return err },
		func() error { _, err := c.Standup(ctx); return err },
	} {
		if err := warm(); err != nil {
			t.Fatalf("warm the model: %v", err)
		}
	}

	const window = 5 * time.Second
	cpu0, wall0 := cpuSeconds(t), time.Now()
	time.Sleep(window)
	cpu := cpuSeconds(t) - cpu0
	wall := time.Since(wall0).Seconds()

	frac := cpu / wall
	t.Logf("idle CPU with 3 resident supervisors + the watch loop: %.3f of one core over %s",
		frac, time.Duration(wall*float64(time.Second)))
	if frac > 0.10 {
		t.Errorf("idle CPU = %.3f of one core, want under 0.10 — SPEC-062 AC2", frac)
	}
}

func mustRuns(t *testing.T, c *Chief, ctx context.Context) []RunStatus {
	t.Helper()
	rs, err := c.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}
