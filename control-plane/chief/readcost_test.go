package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime/pprof"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-846 read-cost proofs (SPEC-055 ### CDT-846 AC1-AC4, AC6, AC7).
//
// The journal is generated under a temp record root ($TMPDIR, through
// newEngine) and served on httptest's own ephemeral loopback port — never the
// live $MROOT, never :8090 (S49). The shape is the 2026-12-16 incident: 92
// runs, about 212,000 events, three runs of 15,000-23,000 events,
// run_progress-heavy, 4 active runs, 8 open GET /v1/stream clients.
//
// AC4 is a read count, not a clock: the journal engine's read hook names every
// row a request decoded, and the gate fails a warm list request that reads an
// unchanged run's rows. No test here asserts a wall-clock claim the CI runner
// cannot honor; the committed bounds are lenient and the 0.5 s / 20 % targets
// are the driver's post-deploy readings on the live chiefd.

// incidentJournal is the generated journal's shape (SPEC-055 AC1/AC6).
type incidentJournal struct {
	// Runs is the run count: 92 on the live journal.
	Runs int
	// BigRuns are the deep runs, each with BigEvents rows (15,000-23,000).
	BigRuns   int
	BigEvents int
	// BaseEvents is the row count of every ordinary run.
	BaseEvents int
	// Active is how many runs are left running (4 on the live journal). The
	// deep runs are active first, the shape the incident showed.
	Active int
	// Halts is how many runs are left halted.
	Halts int
	// HaltReason is the reason those halts journal. Empty is `stalled`, the
	// watchdog's finding the takeover answers; a proof that pages halts names a
	// reason outside the M1 selection set (SPEC-044 M1) so the page scan, not
	// the re-spawn, is what it measures (SPEC-062 ### CDT-897).
	HaltReason string
}

// defaultIncident is the incident shape: 3×21,000 + 89×1,750 lands at about
// 212,000 events over 92 runs.
var defaultIncident = incidentJournal{
	Runs: 92, BigRuns: 3, BigEvents: 21000, BaseEvents: 1750,
	Active: 4, Halts: 6,
}

// gateIncident is the same shape at a size the read-count gate can afford to
// decode in its cold fold: 12 runs, 2 deep runs, over 5,000 events.
var gateIncident = incidentJournal{
	Runs: 12, BigRuns: 2, BigEvents: 1200, BaseEvents: 400,
	Active: 2, Halts: 2,
}

// genCounts is what the generator wrote.
type genCounts struct {
	Events int
	Big    int
	Active int
	Halts  int
}

// incidentRunID is one run's id: a ticket-shaped id the ticket grammar accepts.
func incidentRunID(i int) string { return fmt.Sprintf("CDT-7%03d", i) }

// runStateAt is the run's terminal state by index: the first Active run, then
// the Halts after it, every other run completed.
func runStateAt(i int, spec incidentJournal) (active, halted bool) {
	switch {
	case i < spec.Active:
		return true, false
	case i < spec.Active+spec.Halts:
		return false, true
	default:
		return false, false
	}
}

// generateIncidentJournal writes the incident-shape journal through the
// engine's own append path, one transaction per run, so a 212,000-row build
// costs 92 fsyncs and not 212,000.
func generateIncidentJournal(t *testing.T, eng *journal.Engine, spec incidentJournal) genCounts {
	t.Helper()
	ctx := context.Background()

	counts := genCounts{}
	for i := 0; i < spec.Runs; i++ {
		runID := incidentRunID(i)
		active, halted := runStateAt(i, spec)
		rows := spec.BaseEvents
		if i < spec.BigRuns {
			rows = spec.BigEvents
			counts.Big++
		}
		n, err := genRun(ctx, eng, genRunSpec{RunID: runID, Rows: rows,
			Active: active, Halted: halted, HaltReason: spec.HaltReason})
		if err != nil {
			t.Fatalf("generate %s: %v", runID, err)
		}
		counts.Events += n
		if active {
			counts.Active++
		}
		if halted {
			counts.Halts++
		}
	}
	// The attempt pair the title backfill reads (SPEC-045 ### CDT-809 AC1):
	// one untitled attempt whose sibling carries the journaled title, so a
	// board serve takes the newest-attempt scan the incident took. Both runs
	// end completed, so the running set stays at spec.Active.
	for _, r := range []genRunSpec{
		{RunID: "CDT-809", Ticket: "CDT-809", Rows: 60},
		{RunID: "CDT-809-r2", Ticket: "CDT-809", Rows: 60,
			Title: "Runs list refold cache"},
	} {
		n, err := genRun(ctx, eng, r)
		if err != nil {
			t.Fatalf("generate %s: %v", r.RunID, err)
		}
		counts.Events += n
	}
	return counts
}

// genRunSpec is one generated run: its id and ticket (the id by default), its
// liveness-row depth, its terminal shape, and the title its journal carries.
type genRunSpec struct {
	RunID  string
	Ticket string
	Rows   int
	Active bool
	Halted bool
	Title  string
	// HaltReason is the reason a halted run journals; empty is `stalled`.
	HaltReason string
}

// genRun writes one run's journal in one transaction: the claim and start
// pair, the agent.start intent pair, `Rows` run_progress-heavy liveness rows,
// the optional ticket.title intent row, and the terminal row — a slot grant
// for an active run (the run keeps running), a halt for a halted one, a
// completion for every other.
//
// The rows are legal by the replay's own rules: run_progress, heartbeat, and
// every non-release side effect are running-state rows, so each run's terminal
// row lands last, and the first halt of a reason leaves its full budget.
func genRun(ctx context.Context, eng *journal.Engine, s genRunSpec) (int, error) {
	ticket := s.Ticket
	if ticket == "" {
		ticket = s.RunID
	}
	runID := s.RunID
	n := 0
	err := eng.Transact(ctx, func(tx *journal.Tx) error {
		claim, err := journal.NewEvent(runID, journal.KindRunClaimed,
			journal.ClaimPayload{Owner: "node-agent-1", Token: 1, Ticket: ticket,
				Workflow: "ticket", Model: "sonnet"})
		if err != nil {
			return err
		}
		if _, err := tx.Append(ctx, claim); err != nil {
			return err
		}
		n++

		start, err := journal.NewEvent(runID, journal.KindRunStarted,
			journal.StartPayload{StallLimitS: 3600, ProgressLimitS: 1, Model: "sonnet"})
		if err != nil {
			return err
		}
		if _, err := tx.Append(ctx, start); err != nil {
			return err
		}
		n++

		// The start intent names the host command the detail fold reads, so
		// the served rows carry a host the way the live board's do.
		startIntent, err := journal.NewEvent(runID, journal.KindSideEffect,
			journal.Effect{Effect: agent.EffectStart, Intent: json.RawMessage(
				`{"command":"/usr/local/bin/claude","runner":"native"}`)})
		if err != nil {
			return err
		}
		startIntent.IdempotencyKey = "agent:start:" + runID + "#1"
		intentSeq, err := tx.Append(ctx, startIntent)
		if err != nil {
			return err
		}
		n++
		if err := appendOutcome(ctx, tx, runID, agent.EffectStart, intentSeq); err != nil {
			return err
		}
		n++

		// The liveness tail: run_progress-heavy, a heartbeat every tenth row.
		for i := 0; i < s.Rows; i++ {
			kind := journal.KindRunProgress
			var payload any
			if i%10 == 9 {
				kind = journal.KindHeartbeat
				payload = journal.HeartbeatPayload{Owner: "node-agent-1", Token: 1}
			} else {
				payload = journal.ProgressPayload{LastOutputTS: journal.NowUTC()}
			}
			ev, err := journal.NewEvent(runID, kind, payload)
			if err != nil {
				return err
			}
			if _, err := tx.Append(ctx, ev); err != nil {
				return err
			}
			n++
		}

		// The title the detail fold reads (CDT-763-C3), intent-only, keyed so
		// the append path takes it as the run's one title row.
		if s.Title != "" {
			title, err := journal.NewEvent(runID, journal.KindSideEffect,
				journal.Effect{Effect: journal.EffectTicketTitle,
					Intent: json.RawMessage(fmt.Sprintf(`{"title":%q}`, s.Title))})
			if err != nil {
				return err
			}
			title.IdempotencyKey = "ticket.title:" + runID
			if _, err := tx.Append(ctx, title); err != nil {
				return err
			}
			n++
		}

		switch {
		case s.Active:
			// A running run holds its slot: the queue's ledger row.
			grant, err := journal.NewEvent(runID, journal.KindSideEffect,
				journal.Effect{Effect: "slot.grant", Intent: json.RawMessage(fmt.Sprintf(
					`{"runner":"%s-r1","model":"sonnet","grant_key":"model:sonnet","model_cap":0,"host":"claude-code"}`,
					runID))})
			if err != nil {
				return err
			}
			grant.IdempotencyKey = "queue:slot.grant:" + runID + ":r1:0"
			if _, err := tx.Append(ctx, grant); err != nil {
				return err
			}
			n++
		case s.Halted:
			reason := s.HaltReason
			if reason == "" {
				reason = run.ReasonStalled
			}
			h, err := journal.NewEvent(runID, journal.KindRunHalted,
				journal.HaltPayload{Reason: reason,
					Detail: "the session went quiet", RetryBudget: 2, RetryRemaining: 2})
			if err != nil {
				return err
			}
			if _, err := tx.Append(ctx, h); err != nil {
				return err
			}
			n++
		default:
			done, err := journal.NewEvent(runID, journal.KindRunCompleted,
				journal.CompletePayload{})
			if err != nil {
				return err
			}
			if _, err := tx.Append(ctx, done); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// appendOutcome journals the empty result of the intent at intentSeq, the
// second row of the intent pair the fold pairs up.
func appendOutcome(ctx context.Context, tx *journal.Tx, runID, effect string, intentSeq int64) error {
	out, err := journal.NewEvent(runID, journal.KindSideEffect,
		journal.Effect{Effect: effect, Outcome: json.RawMessage(`{}`), IntentSeq: intentSeq})
	if err != nil {
		return err
	}
	_, err = tx.Append(ctx, out)
	return err
}

// readCostHarness is the harness chiefd over the generated journal: its own
// temp record root, its own journal file, and an ephemeral loopback port.
type readCostHarness struct {
	t    *testing.T
	spec incidentJournal
	eng  *journal.Engine
	chef *Chief
	srv  *httptest.Server
	url  string
}

// newReadCostHarness builds the harness on the incident-shape journal and
// serves it. The port is httptest's own: loopback, ephemeral, never :8090.
func newReadCostHarness(t *testing.T, spec incidentJournal) *readCostHarness {
	t.Helper()
	eng := newEngine(t)
	counts := generateIncidentJournal(t, eng, spec)
	if counts.Big < 3 {
		t.Fatalf("generated %d deep runs, want at least 3", counts.Big)
	}
	if counts.Active != spec.Active {
		t.Fatalf("generated %d active runs, want %d", counts.Active, spec.Active)
	}
	t.Logf("generated journal: %d events, %d runs, %d deep, %d active, %d halted",
		counts.Events, spec.Runs, counts.Big, counts.Active, counts.Halts)

	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "read-cost"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &readCostHarness{t: t, spec: spec, eng: eng, chef: c, srv: srv, url: srv.URL}
}

// openStreams opens n GET /v1/stream clients resumed at the journal tail — the
// shape of 8 console tabs that have caught up (SPEC-055 AC1/AC2/AC3).
func (h *readCostHarness) openStreams(n int) {
	t := h.t
	t.Helper()
	raw := strconv.FormatInt(h.maxSeq(), 10)
	for i := 0; i < n; i++ {
		req, err := http.NewRequest(http.MethodGet, h.url+"/v1/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Last-Event-ID", raw)
		resp, err := h.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /v1/stream answered %d, want a stream", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
			t.Fatalf("Content-Type = %q, want text/event-stream", ct)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		// The client drains the feed, so the hub's queue never fills and the
		// slow-consumer rule never severs a stream mid-measurement.
		body := resp.Body
		go func() {
			buf := make([]byte, 4096)
			for {
				if _, err := body.Read(buf); err != nil {
					return
				}
			}
		}()
	}
}

// maxSeq reads the journal's seq high-water mark.
func (h *readCostHarness) maxSeq() int64 {
	h.t.Helper()
	max, err := journal.MaxSeq(context.Background(), h.eng)
	if err != nil {
		h.t.Fatal(err)
	}
	return max
}

// activeRunIDs lists the runs the journal leaves running.
func (h *readCostHarness) activeRunIDs() []string {
	h.t.Helper()
	var out []string
	for i := 0; i < h.spec.Active; i++ {
		out = append(out, incidentRunID(i))
	}
	return out
}

// progressWriters starts one goroutine per active run appending run_progress,
// the set together at `rate` rows per second — the incident's ~2.2 rows/s
// (SPEC-055 AC3). The writers stop when the test ends.
func (h *readCostHarness) progressWriters(rate float64) {
	h.t.Helper()
	ids := h.activeRunIDs()
	if len(ids) == 0 {
		h.t.Fatal("the generated journal leaves no run running")
	}
	per := time.Duration(float64(time.Second) * float64(len(ids)) / rate)
	done := make(chan struct{})
	var wg sync.WaitGroup
	for _, runID := range ids {
		wg.Add(1)
		go func(runID string) {
			defer wg.Done()
			tick := time.NewTicker(per)
			defer tick.Stop()
			for {
				select {
				case <-done:
					return
				case <-tick.C:
					ev, err := journal.NewEvent(runID, journal.KindRunProgress,
						journal.ProgressPayload{LastOutputTS: journal.NowUTC()})
					if err != nil {
						return
					}
					if _, err := h.eng.Append(context.Background(), ev); err != nil {
						return
					}
				}
			}
		}(runID)
	}
	h.t.Cleanup(func() {
		close(done)
		wg.Wait()
	})
}

// cpuSeconds is the process CPU reading: the user plus system CPU the whole
// test process has burned, in seconds (SPEC-055 AC3).
func cpuSeconds(t *testing.T) float64 {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	return float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 +
		float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
}

// warmGet issues one warm GET, asserts a 200, and decodes the body.
func (h *readCostHarness) warmGet(path string) map[string]any {
	h.t.Helper()
	resp, err := h.srv.Client().Get(h.url + path)
	if err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET %s answered %d, want 200", path, resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		h.t.Fatalf("GET %s: decode: %v", path, err)
	}
	return out
}

// AC1: GET /v1/runs answers on the incident-shape journal inside a generous
// CI-stable bound, with 4 active runs and 8 open streams. The 0.5 s target is
// the driver's post-deploy reading on the live chiefd.
func TestRunsListServesTheGeneratedJournalInsideTheBound(t *testing.T) {
	h := newReadCostHarness(t, defaultIncident)
	h.openStreams(8)
	ctx := context.Background()

	// The cold read builds the cache; the warm read is the one every poll
	// takes.
	if _, err := h.chef.Details(ctx); err != nil {
		t.Fatalf("cold read: %v", err)
	}
	const bound = 2 * time.Second
	for i := 0; i < 3; i++ {
		start := time.Now()
		out := h.warmGet("/v1/runs")
		elapsed := time.Since(start)
		runs, _ := out["runs"].([]any)
		t.Logf("warm GET /v1/runs: %s over %d rows", elapsed.Round(time.Millisecond), len(runs))
		if len(runs) < h.spec.Runs {
			t.Fatalf("GET /v1/runs served %d rows, want the %d-run board",
				len(runs), h.spec.Runs)
		}
		if elapsed > bound {
			t.Fatalf("warm GET /v1/runs took %s, want under the %s CI bound", elapsed, bound)
		}
	}
}

// AC2: GET /v1/halts answers on the same journal inside the same bound, and
// its answer equals the full halt fold.
func TestHaltsServesTheGeneratedJournalInsideTheBound(t *testing.T) {
	h := newReadCostHarness(t, defaultIncident)
	h.openStreams(8)
	ctx := context.Background()

	want := fullHaltRows(t, h.chef)
	if len(want) < h.spec.Halts {
		t.Fatalf("the full fold answered %d halts, want at least %d",
			len(want), h.spec.Halts)
	}
	if _, err := h.chef.Halts(ctx); err != nil {
		t.Fatalf("cold halts read: %v", err)
	}
	const bound = 2 * time.Second
	for i := 0; i < 3; i++ {
		start := time.Now()
		served := h.warmHaltRows()
		elapsed := time.Since(start)
		t.Logf("warm GET /v1/halts: %s over %d rows", elapsed.Round(time.Millisecond), len(served))
		if len(served) != len(want) {
			t.Fatalf("GET /v1/halts served %d rows, want the full fold's %d",
				len(served), len(want))
		}
		// The answer, not just its size: every served field of every halt row
		// is the full fold's (SPEC-055 AC2).
		for j := range want {
			if served[j] != want[j] {
				t.Errorf("halt row %d = %+v, want the full fold's %+v", j, served[j], want[j])
			}
		}
		if elapsed > bound {
			t.Fatalf("warm GET /v1/halts took %s, want under the %s CI bound", elapsed, bound)
		}
	}
}

// warmHaltRows GETs /v1/halts and decodes the served rows into their own type,
// so the AC2 proof compares fields.
func (h *readCostHarness) warmHaltRows() []HaltReport {
	h.t.Helper()
	resp, err := h.srv.Client().Get(h.url + "/v1/halts")
	if err != nil {
		h.t.Fatalf("GET /v1/halts: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET /v1/halts answered %d, want 200", resp.StatusCode)
	}
	var body struct {
		Halts []HaltReport `json:"halts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		h.t.Fatalf("GET /v1/halts: decode: %v", err)
	}
	return body.Halts
}

// AC3: with no request open, 4 progress writers at the incident rate, and 8
// open streams, the serving process stays under a generous CPU bound. The
// spec's 20%-of-one-core target is the live reading; this proves the shape —
// idle serving costs a fraction of a core, not a journal replay per stream
// tick.
func TestIdleCPUWithFourProgressWritersStaysUnderTheBound(t *testing.T) {
	h := newReadCostHarness(t, defaultIncident)
	h.openStreams(8)
	ctx := context.Background()
	if _, err := h.chef.Details(ctx); err != nil {
		t.Fatalf("warm the cache: %v", err)
	}
	// The streams take their first tail tick before the window opens, so the
	// measured span is steady-state idle, not connect cost.
	time.Sleep(600 * time.Millisecond)
	h.progressWriters(2.2)

	const window = 3 * time.Second
	// SPEC-055 AC3's bar is under 0.20 of one core. The committed bound is
	// 0.25: the measured reading on this harness is 0.003, so the 0.05 margin
	// is CI noise (a loaded runner's scheduler, the Go runtime's own startup),
	// and the bar stays honest — a journal replay per stream tick lands orders
	// of magnitude above it.
	const bound = 0.25 // of one core
	cpu0, wall0 := cpuSeconds(t), time.Now()
	time.Sleep(window)
	cpu := cpuSeconds(t) - cpu0
	wall := time.Since(wall0).Seconds()
	frac := cpu / wall
	t.Logf("idle CPU: %.3f of one core over %s (bound %.2f)", frac,
		time.Duration(wall*float64(time.Second)), bound)
	if frac > bound {
		t.Fatalf("idle CPU used %.3f of one core, want under the %.2f bound", frac, bound)
	}
}

// AC4: the read-count gate. A warm list request reads no run's rows that have
// not changed since the last fold. Counted, never timed.
func TestWarmListRequestsReadNoUnchangedRunRows(t *testing.T) {
	eng := newEngine(t)
	counts := generateIncidentJournal(t, eng, gateIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "read-cost"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()

	var (
		mu    sync.Mutex
		stats []journal.ReadStat
	)
	hook := func(s journal.ReadStat) {
		mu.Lock()
		stats = append(stats, s)
		mu.Unlock()
	}

	// Warm the cache uncounted: the cold fold is the read the cache replaces,
	// never the proof.
	if _, err := c.Details(ctx); err != nil {
		t.Fatalf("cold read: %v", err)
	}
	if _, err := c.Halts(ctx); err != nil {
		t.Fatalf("cold halts read: %v", err)
	}
	eng.SetReadHook(hook)
	defer eng.SetReadHook(nil)

	// The gate: three warm list requests over an unchanged journal, counting
	// every decoded row.
	for i, path := range []string{"/runs", "/halts", "/runs"} {
		mu.Lock()
		stats = nil
		mu.Unlock()

		var err error
		switch path {
		case "/runs":
			_, err = c.Details(ctx)
		case "/halts":
			_, err = c.Halts(ctx)
		}
		if err != nil {
			t.Fatalf("warm read %d (%s): %v", i, path, err)
		}
		mu.Lock()
		rows := decodedRowsOf(stats)
		mu.Unlock()
		t.Logf("warm request %d (%s) decoded %d journal rows over %d reads",
			i, path, rows.total, len(stats))
		if rows.total != 0 {
			t.Errorf("warm GET /v1%s decoded %d rows of unchanged runs: %v — "+
				"SPEC-055 AC4: a warm list request reads only the seq high-water check "+
				"and the tail appended since the last fold", path, rows.total, rows.byRun)
		}
	}

	// Freshness, bound one serve, carried by the engine's commit hook (SPEC-062
	// AC4): a halt appended after the warm read reaches the next one with NO
	// decode of the changed run — the commit hook adopts the tail row into the
	// model, so the row that was the SPEC-055 tail read no longer costs a decode.
	// The proof is that the appended halt stands in the very next read while no
	// run decodes.
	changed := incidentRunID(0) // an active run: the halt is a legal row
	appendRunEvent(t, eng, changed, journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonOperatorHalt, Detail: "the operator stopped it",
			RetryBudget: 2, RetryRemaining: 2})
	mu.Lock()
	stats = nil
	mu.Unlock()
	haltsAfter, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("halts after the append: %v", err)
	}
	mu.Lock()
	rows := decodedRowsOf(stats)
	mu.Unlock()
	t.Logf("request after one appended row decoded %d rows over %d reads: %v",
		rows.total, len(stats), rows.byRun)
	if !hasHalt(haltsAfter, changed) {
		t.Errorf("the halt appended after the warm read did not stand in the next: %v — "+
			"SPEC-062 AC4: a write through the engine's commit hook reaches the next serve",
			changed)
	}
	if rows.total != 0 {
		t.Errorf("the read after an appended row decoded %d journal rows: %v — SPEC-062 AC4: "+
			"the commit hook adopts the tail, so an appended row costs no run decode",
			rows.total, rows.byRun)
	}
	if counts.Events < 4000 {
		t.Fatalf("the generated journal carries %d events, want a journal deep enough to prove the gate",
			counts.Events)
	}
}

// AC4, the seam's blind spot: an untitled run the journal has closed. The
// title reading comes from the store, and the ticket.title row a closed run
// admits no side effect for (journal.applySideEffect) must cost no serve that
// run's whole history — the checked append reads every row of the run to be
// refused, every serve, so the fold skips the append a terminal state refuses
// and keeps the reading.
func TestWarmServeOfAnUntitledTerminalRunReadsNothing(t *testing.T) {
	eng := newEngine(t)
	root := os.Getenv("DEVTEAM_MROOT")
	generateIncidentJournal(t, eng, gateIncident)

	// The gate journal leaves runs 4 and beyond completed and untitled; the
	// store names an H1 for one of those tickets.
	terminal := incidentRunID(4)
	if err := os.MkdirAll(filepath.Join(root, ".claude", "backlog"), 0o755); err != nil {
		t.Fatal(err)
	}
	item := "---\nstatus: open\n---\n\n# The list read the cache serves\n"
	if err := os.WriteFile(filepath.Join(root, ".claude", "backlog", terminal+".md"),
		[]byte(item), 0o644); err != nil {
		t.Fatal(err)
	}

	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "read-cost"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()
	if _, err := c.Details(ctx); err != nil {
		t.Fatalf("cold read: %v", err)
	}

	var (
		mu    sync.Mutex
		rows  = decodedRows{byRun: map[string]int{}}
		reads int
	)
	hook := func(s journal.ReadStat) {
		mu.Lock()
		reads++
		if s.RunID != "" {
			rows.total += s.Rows
			rows.byRun[s.RunID] += s.Rows
		}
		for runID, n := range s.PerRun {
			rows.total += n
			rows.byRun[runID] += n
		}
		mu.Unlock()
	}
	eng.SetReadHook(hook)
	defer eng.SetReadHook(nil)

	served, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("warm read: %v", err)
	}
	mu.Lock()
	got, byRun, n := rows.total, rows.byRun, reads
	mu.Unlock()
	t.Logf("warm serve of the untitled terminal run decoded %d journal rows over %d reads: %v",
		got, n, byRun)
	if got != 0 {
		t.Errorf("a warm list read decoded %d rows for the untitled terminal run %s: %v — "+
			"SPEC-055 AC4: a title row the closed run refuses is no reason to decode its history",
			got, terminal, byRun)
	}
	row, ok := findDetail(served, terminal)
	if !ok {
		t.Fatalf("the terminal run %s is absent from the served board", terminal)
	}
	if row.State != "completed" {
		t.Errorf("the seeded run reads %q, want the closed state the test planted", row.State)
	}
	if row.Title != "The list read the cache serves" {
		t.Errorf("the closed run's title reading = %q, want the store's H1: the fold keeps the reading",
			row.Title)
	}
}

// decodedRows is the gate's reading: every row a request decoded, by run.
type decodedRows struct {
	total int
	byRun map[string]int
}

// decodedRowsOf folds the counted reads into one per-run tally.
func decodedRowsOf(stats []journal.ReadStat) decodedRows {
	out := decodedRows{byRun: map[string]int{}}
	for _, s := range stats {
		if s.RunID != "" {
			out.total += s.Rows
			out.byRun[s.RunID] += s.Rows
			continue
		}
		for runID, n := range s.PerRun {
			out.total += n
			out.byRun[runID] += n
		}
	}
	return out
}

// AC6: the cached list reads answer exactly the full-read fold, and a row
// appended after one read stands in the next (the CDT-822 AC7 freshness bound:
// one serve).
func TestCachedListReadsMatchTheFullFold(t *testing.T) {
	eng := newEngine(t)
	spec := incidentJournal{Runs: 10, BigRuns: 2, BigEvents: 700,
		BaseEvents: 250, Active: 2, Halts: 3}
	counts := generateIncidentJournal(t, eng, spec)
	t.Logf("parity journal: %d events over %d runs", counts.Events, spec.Runs)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "read-cost"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	ctx := context.Background()
	// The parity is between two reads of one journal, and the quiet reading is a
	// clock reading: the cached serve folds at its own instant, the full fold at
	// the next, so on the 1 s stall limit this fixture pins, a fold that outlasts
	// the bound answers needs_operator on one side only. One pinned clock is the
	// one instant both reads read.
	boardClock := time.Now().UTC()
	c.Now = func() time.Time { return boardClock }

	served, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("cached read: %v", err)
	}
	want := fullDetailRows(t, c)
	if len(served) != len(want) {
		t.Fatalf("served %d rows, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("row %d differs:\n served %+v\n  want %+v", i, served[i], want[i])
		}
	}
	halts, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("cached halts: %v", err)
	}
	fullHalts := fullHaltRows(t, c)
	if len(halts) != len(fullHalts) {
		t.Fatalf("served %d halts, want %d", len(halts), len(fullHalts))
	}
	for i := range fullHalts {
		if halts[i] != fullHalts[i] {
			t.Errorf("halt %d = %+v, want %+v", i, halts[i], fullHalts[i])
		}
	}

	// Freshness, bound one serve, on a progress-derived reading: a running run
	// quiet past its 1 s no-progress bound is the board's needs_operator
	// (SPEC-044 ### CDT-671 AC3). The journal's rows are stamped at generation
	// time, so on a clock 30 s ahead every active run reads quiet; the progress
	// row the test appends carries the clock's own stamp, and the very next
	// read must clear the flag. State alone would stand for both reads — the
	// quiet reading is the one the row moves.
	clock := time.Now().UTC().Add(30 * time.Second)
	c.Now = func() time.Time { return clock }
	running := servedRunningIDs(t, c, ctx)
	if len(running) < 2 {
		t.Fatalf("the generated journal leaves %d runs running, want at least 2", len(running))
	}
	before, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("read before the progress row: %v", err)
	}
	row, ok := findDetail(before, running[0])
	if !ok || !row.NeedsOperator {
		t.Fatalf("the quiet running run %s reads %+v, want needs_operator before the append",
			running[0], row)
	}
	appendRunEvent(t, eng, running[0], journal.KindRunProgress,
		journal.ProgressPayload{LastOutputTS: journal.FormatTS(clock)})
	if _, err := c.Details(ctx); err != nil {
		t.Fatalf("read that served the progress row: %v", err)
	}
	next, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("read after the progress row: %v", err)
	}
	row, ok = findDetail(next, running[0])
	if !ok {
		t.Fatalf("the run %s vanished from the board", running[0])
	}
	if row.State != "running" || row.NeedsOperator {
		t.Errorf("the progress row appended after one read did not stand in the next: %+v — "+
			"want the run running and off the operator's list", row)
	}
	// The same serve answers what the full fold answers at the new tail.
	if want := fullDetailRows(t, c); !reflect.DeepEqual(next, want) {
		for i := range want {
			if i < len(next) && !reflect.DeepEqual(next[i], want[i]) {
				t.Errorf("row %d after the progress row differs:\n served %+v\n  want %+v",
					i, next[i], want[i])
			}
		}
		t.Errorf("the read after the progress row is not the full fold (%d rows served, %d wanted)",
			len(next), len(want))
	}

	appendRunEvent(t, eng, running[0], journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonOperatorHalt, Detail: "the operator stopped it",
			RetryBudget: 2, RetryRemaining: 2})
	afterHalt, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("read after the halt: %v", err)
	}
	row, ok = findDetail(afterHalt, running[0])
	if !ok || row.State != "halted:operator_halt" {
		t.Fatalf("the halt did not stand in the board read: %+v", row)
	}
	haltsAfter, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("halts after the halt: %v", err)
	}
	if !hasHalt(haltsAfter, running[0]) {
		t.Errorf("the halt row appended after one read did not stand in the next halts report")
	}

	appendRunEvent(t, eng, running[1], journal.KindRunCompleted, journal.CompletePayload{})
	afterDone, err := c.Details(ctx)
	if err != nil {
		t.Fatalf("read after the completion: %v", err)
	}
	row, ok = findDetail(afterDone, running[1])
	if !ok || row.State != "completed" {
		t.Errorf("the completion row did not stand in the next read: %+v", row)
	}
}

// AC7: the profile that names the hot path. With DEVTEAM_CPUPROFILE set to an
// absolute path under $TMPDIR, the warm list reads run inside a CPU profile
// the driver reads with `go tool pprof -top`. Unset, the test skips: the suite
// never writes a profile into the repo (SPEC-055 AC6).
func TestRunsListCPUProfile(t *testing.T) {
	path := os.Getenv("DEVTEAM_CPUPROFILE")
	if path == "" {
		t.Skip("DEVTEAM_CPUPROFILE is unset: the profile is the driver's reading")
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("DEVTEAM_CPUPROFILE must be an absolute path under $TMPDIR, got %q", path)
	}
	h := newReadCostHarness(t, defaultIncident)
	h.openStreams(8)
	ctx := context.Background()
	if _, err := h.chef.Details(ctx); err != nil {
		t.Fatalf("warm the cache: %v", err)
	}
	if _, err := h.chef.Halts(ctx); err != nil {
		t.Fatalf("warm the halts read: %v", err)
	}

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := pprof.StartCPUProfile(f); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if _, err := h.chef.Details(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := h.chef.Halts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	pprof.StopCPUProfile()
	t.Logf("CPU profile written to %s over 30 warm list + halts reads", path)
}

// --- the full-read references and small helpers ----------------------------

// fullDetailRows computes the detail board the cache serves by the full read
// the cache replaced: every run decoded, the live-work fold over it, and the
// detail fold over the decoded rows. AC6's parity reference.
func fullDetailRows(t *testing.T, c *Chief) []RunDetail {
	t.Helper()
	ctx := context.Background()
	statuses := fullBoardRows(t, c)
	out := make([]RunDetail, 0, len(statuses))
	for _, rs := range statuses {
		events, err := c.eng.Events(ctx, rs.RunID)
		if err != nil {
			t.Fatal(err)
		}
		host, premise, title := detailFold(events)
		d := RunDetail{RunStatus: rs, Premise: premise, Attempt: attemptFromRunID(rs.RunID)}
		d.Host = string(host)
		if d.Host == "" {
			d.Host = rs.Host
		}
		d.Title = title
		if d.Title == "" {
			d.Title = rs.Title
		}
		d.WallclockCapS, d.IterationCapS = capsFromJournal(events)
		if host != "" {
			d.ResumeSupported = hostadapter.ResumeRoute(host)
		}
		out = append(out, d)
	}
	return out
}

// fullHaltRows folds every halt row of the journal by the full read the cache
// replaced: every run decoded, its halts collected, (run id, seq) order.
func fullHaltRows(t *testing.T, c *Chief) []HaltReport {
	t.Helper()
	ctx := context.Background()
	ids, err := c.runIDsFull(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out []HaltReport
	for _, id := range ids {
		st, err := c.eng.RunState(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range st.Halts {
			out = append(out, haltReport(id, h))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RunID != out[j].RunID {
			return out[i].RunID < out[j].RunID
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

// servedRunningIDs lists the running runs the board serves, in board order.
func servedRunningIDs(t *testing.T, c *Chief, ctx context.Context) []string {
	t.Helper()
	runs, err := c.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, rs := range runs {
		if rs.State == "running" {
			out = append(out, rs.RunID)
		}
	}
	return out
}

// appendRunEvent journals one row through the engine's append path.
func appendRunEvent(t *testing.T, eng *journal.Engine, runID string,
	kind journal.Kind, payload any) {
	t.Helper()
	ev, err := journal.NewEvent(runID, kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
}

func findDetail(rows []RunDetail, runID string) (RunDetail, bool) {
	for _, d := range rows {
		if d.RunID == runID {
			return d, true
		}
	}
	return RunDetail{}, false
}

func hasHalt(rows []HaltReport, runID string) bool {
	for _, h := range rows {
		if h.RunID == runID {
			return true
		}
	}
	return false
}
