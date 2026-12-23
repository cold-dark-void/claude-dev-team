package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-897 halts proofs (SPEC-062 § "### CDT-897", AC1–AC4).
//
// The 2026-12-22 incident (chiefd 0.9.64, 54 halts, one active run) served
// GET /v1/halts in 5.1–15.4 s and burned 119% of a core between requests:
// `ScanHalts` appended an intent line and an outcome line per undelivered halt
// on every 5 s tick, the delivered-set memo keyed on the record's (size, mtime)
// was invalidated by that, and every serve and every tick parsed the whole
// 1,266,185,917-byte record. SPEC-062 keeps the halt rows and the delivered set
// in the read model, tails the record from its last-read offset, and bounds the
// retry of an unchanged failing page at one attempt per 60 s per halt.
//
// The proofs are counts, not clocks: the journal's read-count seam names every
// row a serve decoded, the page record's read-byte seam names every byte it
// read. The one timing bound the spec commits is the p95 AC1 states.
//
// The harness is the read-cost harness: its own temp record root, its own
// journal, an ephemeral loopback port — never the live journal, :8090, or a
// committed artifact.

// cdt897AC1Halts, cdt897AC1Active, and cdt897AC1Runs are AC1's stated floor:
// "an incident-shape journal with at least 50 halts and one active run".
const (
	cdt897AC1Halts  = 50
	cdt897AC1Active = 1
	cdt897AC1Runs   = 48
)

// cdt897Incident is AC1's shape: 60 runs, one active (the progress-heavy one),
// 54 halts. The halts carry the workflow halt — the stalled halt is the
// takeover's own answer (SPEC-044 M1), so a proof of the halt surface names a
// halt the takeover leaves on the record.
var cdt897Incident = incidentJournal{
	Runs: 60, BigRuns: 1, BigEvents: cdt892AC1HeavyRow, BaseEvents: 1200,
	Active: 1, Halts: 54, HaltReason: run.ReasonWorkflowHalt,
}

// cdt897RetryIncident is AC4's journal: the same halt count at a size the
// 12-tick retry proof can walk twelve times. It leaves no run running, so the
// pass measures the page cadence and nothing else.
var cdt897RetryIncident = incidentJournal{
	Runs: 60, BaseEvents: 20, Active: 0, Halts: 54, HaltReason: run.ReasonOperatorHalt,
}

// cdt897SourceName names the journal the proofs read, for the log line.
func cdt897SourceName() string {
	if src := strings.TrimSpace(os.Getenv("CDT897_RUN_DB")); src != "" {
		return "the read-only copy at " + src
	}
	return "the generated incident shape"
}

// cdt897JournalSource opens the AC1 journal in a temp record root and answers
// its engine and its measured counts: the generated incident shape when
// CDT897_RUN_DB names nothing, the copy when it names a journal (the shared
// copy arm, which reads the named journal and never writes it).
func cdt897JournalSource(t *testing.T, spec incidentJournal) (*journal.Engine, genCounts) {
	t.Helper()
	if eng, shape, copied := cdt892JournalCopy(t, "CDT897_RUN_DB", cdt892AC1Stall); copied {
		cdt897Floor(t, shape.Runs, shape.Active, shape.Halts, "the copy")
		return eng, shape.genCounts
	}
	eng := newEngine(t)
	counts := generateIncidentJournal(t, eng, spec)
	if counts.Halts < spec.Halts {
		t.Fatalf("generated %d halted runs, the spec names %d", counts.Halts, spec.Halts)
	}
	t.Logf("AC1 source: the generated incident shape — %d events, %d runs, %d active, "+
		"%d halted", counts.Events, spec.Runs, counts.Active, counts.Halts)
	cdt897Floor(t, spec.Runs+2, counts.Active, counts.Halts, "the generated journal")
	return eng, counts
}

// cdt897Floor enforces AC1's floor on the journal a proof measured, so no proof
// passes on a journal too shallow to be the incident.
func cdt897Floor(t *testing.T, runs, active, halts int, what string) {
	t.Helper()
	if halts < cdt897AC1Halts {
		t.Fatalf("%s answers %d halts, AC1 asks at least %d", what, halts, cdt897AC1Halts)
	}
	if active < cdt897AC1Active {
		t.Fatalf("%s answers %d active runs, AC1 asks at least %d", what, active, cdt897AC1Active)
	}
	if runs < cdt897AC1Runs {
		t.Fatalf("%s answers %d runs, AC1 asks at least %d", what, runs, cdt897AC1Runs)
	}
}

// cdt897Harness is AC1's serving harness: the AC1 journal, a Chief over it, and
// httptest's own ephemeral loopback port — never :8090.
type cdt897Harness struct {
	t    *testing.T
	eng  *journal.Engine
	chef *Chief
	srv  *httptest.Server
	url  string
}

// newCDT897Harness builds the harness on the AC1 journal. The master-log seam is
// the stub the record root needs: the copy's tickets are generated ids no master
// names, and 54 halted rows must not cost 54 refused git reads per serve
// (SPEC-044 ### CDT-822 AC2's law is one read per ref change, and a temp root
// has no ref to key on).
func newCDT897Harness(t *testing.T, spec incidentJournal, phone *fakePhone) *cdt897Harness {
	t.Helper()
	eng, counts := cdt897JournalSource(t, spec)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt897"},
		&fakeModels{model: "sonnet", source: "map"}, phone)
	c.gitRun = func(context.Context, string, ...string) (string, error) { return "", nil }
	t.Logf("harness journal: %d events, %d active, %d halted (%s)",
		counts.Events, counts.Active, counts.Halts, cdt897SourceName())
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &cdt897Harness{t: t, eng: eng, chef: c, srv: srv, url: srv.URL}
}

// haltsGET serves GET /v1/halts through the harness's own client and decodes
// the rows it answers.
func (h *cdt897Harness) haltsGET() []HaltReport {
	h.t.Helper()
	var body struct {
		Halts []HaltReport `json:"halts"`
	}
	h.get("/v1/halts", &body)
	return body.Halts
}

// get serves one GET through the harness's own client into a typed answer.
func (h *cdt897Harness) get(path string, into any) {
	h.t.Helper()
	resp, err := h.srv.Client().Get(h.url + path)
	if err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET %s answered %d, want 200", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		h.t.Fatalf("GET %s: decode: %v", path, err)
	}
}

// cdt897Cost is one measured window over both read seams.
type cdt897Cost struct {
	// rows is every journal row the window decoded.
	rows decodedRows
	// reads counts the journal reads the seam saw: a per-run full read
	// (Engine.Events) and a read that spans runs (AllEvents, EventsAfter) are
	// reads even when they decode nothing, and AC3 names both.
	reads int
	// bytes is every byte the window read off the page record.
	bytes int
}

// cdt897Measure runs fn with the journal's read-count seam and the page
// record's read-byte seam installed and answers what they counted.
func cdt897Measure(t *testing.T, eng *journal.Engine, c *Chief, fn func()) cdt897Cost {
	t.Helper()
	var (
		mu    sync.Mutex
		stats []journal.ReadStat
		bytes int
	)
	eng.SetReadHook(func(s journal.ReadStat) {
		mu.Lock()
		stats = append(stats, s)
		mu.Unlock()
	})
	defer eng.SetReadHook(nil)
	c.SetPageReadHook(func(s PageReadStat) {
		mu.Lock()
		bytes += s.Bytes
		mu.Unlock()
	})
	defer c.SetPageReadHook(nil)
	fn()
	mu.Lock()
	defer mu.Unlock()
	return cdt897Cost{rows: decodedRowsOf(stats), reads: len(stats), bytes: bytes}
}

// cdt897DeliverPages closes every halt's page with a delivered outcome, written
// through the record as a page that landed writes it — one append of every
// outcome line, so the model tails them in one read.
func cdt897DeliverPages(t *testing.T, c *Chief) int {
	t.Helper()
	ctx := context.Background()
	halts, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("halts before the pages: %v", err)
	}
	path, err := c.notifyPath()
	if err != nil {
		t.Fatal(err)
	}
	recs := make([]notifyRecord, 0, len(halts))
	for _, h := range halts {
		recs = append(recs, notifyRecord{
			Kind: "outcome", TS: journal.NowUTC(), RunID: h.RunID, HaltSeq: h.Seq,
			Delivered: true,
		})
	}
	if err := appendJSONL(path, recs); err != nil {
		t.Fatalf("close the pages: %v", err)
	}
	return len(recs)
}

// seedCDT897PageRecord writes the page record a warm serve must tail with BOTH
// outcome arms the record carries: one page that closed delivered (the served
// row's `Notified` is true) and one that failed with the channel's error (the
// halt stays undelivered, the record's at-least-once posture, so `Notified` is
// false). The halts are the fixture's own, so both flags reach the served report
// and the full-fold comparison covers each. An absent record proves the 0-byte
// read and the fold equality vacuously — this seed is what makes them bite.
func seedCDT897PageRecord(t *testing.T, c *Chief, ctx context.Context) (notifyKey, notifyKey) {
	t.Helper()
	halts, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("halts before the seed: %v", err)
	}
	if len(halts) < 2 {
		t.Fatalf("the fixture carries %d halts, the seed names two", len(halts))
	}
	path, err := c.notifyPath()
	if err != nil {
		t.Fatal(err)
	}
	landed := notifyKey{RunID: halts[0].RunID, Seq: halts[0].Seq}
	failed := notifyKey{RunID: halts[1].RunID, Seq: halts[1].Seq}
	recs := []notifyRecord{
		{Kind: "outcome", TS: journal.NowUTC(), RunID: landed.RunID,
			HaltSeq: landed.Seq, Delivered: true},
		{Kind: "outcome", TS: journal.NowUTC(), RunID: failed.RunID,
			HaltSeq: failed.Seq, Error: "intercom: no session id"},
	}
	if err := appendJSONL(path, recs); err != nil {
		t.Fatalf("seed the page record: %v", err)
	}
	return landed, failed
}

// AC1: on the AC1 journal — the read-only copy CDT897_RUN_DB names, the
// generated incident shape when it names none — a warm GET /v1/halts decodes 0
// journal rows through the read-count seam, reads 0 bytes of the unchanged page
// record through the read-byte seam, and answers every row and field equal to
// the full fold (the halt rows plus the delivered set of the whole record).
//
// The record is seeded with a delivered and an undelivered outcome before the
// warm-up, so the 0-byte read is a read of a non-empty record and the fold
// equality compares a true and a false `Notified` beside all-false rows.
func TestCDT897WarmHaltsServeReadsNothing(t *testing.T) {
	h := newCDT897Harness(t, cdt897Incident, &fakePhone{})
	ctx := context.Background()
	// One pinned clock judges the served read and the full-fold read: the quiet
	// reading of the running run is a clock reading, and the two reads must
	// answer the same instant (the CDT-846 AC6 precedent).
	foldClock := time.Now().UTC()
	h.chef.Now = func() time.Time { return foldClock }
	landed, failed := seedCDT897PageRecord(t, h.chef, ctx)

	// Warm-up: the cold fold the read model replaces, and the cold read of the
	// record it tails.
	served := h.haltsGET()
	if len(served) < cdt897AC1Halts {
		t.Fatalf("GET /v1/halts served %d rows, AC1 asks at least %d", len(served), cdt897AC1Halts)
	}
	cost := cdt897Measure(t, h.eng, h.chef, func() {
		served = h.haltsGET()
	})
	t.Logf("warm GET /v1/halts over %d halts (a seeded record of %d bytes): "+
		"%d journal rows over %d reads, %d page-record bytes",
		len(served), fileSize(haltsRecordPath(t, h.chef)), cost.rows.total, cost.reads, cost.bytes)
	if cost.rows.total != 0 {
		t.Errorf("warm GET /v1/halts decoded %d journal rows: %v — SPEC-062 ### CDT-897 AC1: "+
			"a warm halts serve reads the seq check and the tail appended since the last fold",
			cost.rows.total, cost.rows.byRun)
	}
	if cost.bytes != 0 {
		t.Errorf("warm GET /v1/halts read %d bytes of an unchanged page record — "+
			"SPEC-062 ### CDT-897 AC1: the record is tailed from its last-read offset",
			cost.bytes)
	}
	// The record the proof seeded stands in the served answer with both arms:
	// the warm 0-byte read above was a read of a record that carries answers.
	if !haltNotified(served, landed.RunID, landed.Seq) {
		t.Errorf("the seeded delivered outcome did not stand in the served report: %+v", landed)
	}
	if haltNotified(served, failed.RunID, failed.Seq) {
		t.Errorf("an undelivered outcome counted as notified: %+v", failed)
	}
	nTrue := 0
	for _, r := range served {
		if r.Notified {
			nTrue++
		}
	}
	t.Logf("served Notified arms: %d true, %d false", nTrue, len(served)-nTrue)

	// The answer, not just its cost: the full fold the read model replaced —
	// every run decoded, the whole page record read.
	fullFoldReset(t, h.chef)
	want, err := h.chef.haltsFull(ctx)
	if err != nil {
		t.Fatalf("the full fold: %v", err)
	}
	if len(served) != len(want) {
		t.Fatalf("GET /v1/halts served %d rows, the full fold answers %d", len(served), len(want))
	}
	wantTrue := 0
	for i := range want {
		if want[i].Notified {
			wantTrue++
		}
		if served[i] != want[i] {
			t.Errorf("halt %d differs:\n served %+v\n  want %+v", i, served[i], want[i])
		}
	}
	if wantTrue == 0 || wantTrue == len(want) {
		t.Errorf("the full fold answers %d of %d rows delivered: the golden set carries "+
			"one Notified arm only, so the equality above proves nothing about the other",
			wantTrue, len(want))
	}
}

// AC1: over 20 warm requests after one warm-up, the nearest-rank p95 (the 19th
// of 20 ascending) is under 200 ms for both GET /v1/halts and GET /v1/runs.
func TestCDT897WarmReadP95Under200ms(t *testing.T) {
	h := newCDT897Harness(t, cdt897Incident, &fakePhone{})
	ctx := context.Background()
	if _, err := h.chef.Runs(ctx); err != nil { // warm the board
		t.Fatalf("warm the board: %v", err)
	}
	ids := h.chef.boardIDs()
	if len(ids) < cdt897AC1Runs {
		t.Fatalf("the board carries %d runs, AC1 asks at least %d", len(ids), cdt897AC1Runs)
	}
	const bound = 200 * time.Millisecond
	for _, path := range []string{"/v1/halts", "/v1/runs"} {
		h.haltsGET() // the warm-up read the spec names (the model's cold fold)
		h.warmGet(path)
		samples := timedGet(t, &readCostHarness{t: t, srv: h.srv, url: h.url}, path, 20)
		p := p95(samples)
		t.Logf("GET %s p95 = %s (bound %s)", path, p.Round(time.Millisecond), bound)
		if p >= bound {
			t.Errorf("GET %s p95 = %s, want under the %s bound — SPEC-062 ### CDT-897 AC1",
				path, p, bound)
		}
	}
}

// AC2: a halt row appended through the engine's write path, and a delivered
// outcome appended to the page record, both stand in the very next serve — the
// read model is updated on the commit hook and on the record append, so no
// serve rebuilds either answer from the journal or the whole record.
func TestCDT897HaltAndDeliveredStandInTheNextServe(t *testing.T) {
	h := newCDT897Harness(t, cdt897Incident, &fakePhone{})
	ctx := context.Background()
	if _, err := h.chef.Halts(ctx); err != nil { // warm
		t.Fatalf("warm halts: %v", err)
	}

	// A new halt row: an active run the journal leaves running.
	changed := incidentRunID(0)
	appendRunEvent(t, h.eng, changed, journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonOperatorHalt, Detail: "the operator stopped it",
			RetryBudget: 2, RetryRemaining: 2})
	cost := cdt897Measure(t, h.eng, h.chef, func() {
		halts, err := h.chef.Halts(ctx)
		if err != nil {
			t.Fatalf("halts after the append: %v", err)
		}
		if !hasHalt(halts, changed) {
			t.Errorf("the halt appended before this serve did not stand in it: %v", halts)
		}
	})
	t.Logf("serve after one appended halt row: %d journal rows over %d reads, "+
		"%d page-record bytes", cost.rows.total, cost.reads, cost.bytes)
	if cost.rows.total != 0 {
		t.Errorf("the serve after an appended halt decoded %d journal rows: %v — "+
			"SPEC-062 ### CDT-897 AC2: the commit hook carries the halt into the model",
			cost.rows.total, cost.rows.byRun)
	}

	// A delivered outcome, written as a page that landed writes it.
	path, err := h.chef.notifyPath()
	if err != nil {
		t.Fatal(err)
	}
	halts, err := h.chef.Halts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target := halts[0]
	if target.Notified {
		t.Fatal("the fixture's first halt is already delivered")
	}
	if err := appendJSONL(path, []notifyRecord{{
		Kind: "outcome", TS: journal.NowUTC(), RunID: target.RunID, HaltSeq: target.Seq,
		Delivered: true,
	}}); err != nil {
		t.Fatal(err)
	}
	cost = cdt897Measure(t, h.eng, h.chef, func() {
		halts, err = h.chef.Halts(ctx)
		if err != nil {
			t.Fatalf("halts after the outcome: %v", err)
		}
	})
	for _, hl := range halts {
		if hl.RunID == target.RunID && hl.Seq == target.Seq && !hl.Notified {
			t.Errorf("the delivered outcome appended before this serve did not stand in it: %+v",
				hl)
		}
	}
	if cost.rows.total != 0 {
		t.Errorf("the serve after a delivered outcome decoded %d journal rows: %v",
			cost.rows.total, cost.rows.byRun)
	}
}

// AC2: the page record is read incrementally. Once the model has read it to its
// end, an appended line parses only the bytes past the last-read offset — never
// the whole record — and a record that shrank (a truncation) is read again from
// offset 0. No existing line is deleted or rewritten (record-ownership row 15).
func TestCDT897PageRecordReadIsIncremental(t *testing.T) {
	eng := newEngine(t)
	seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "stopped by the operator")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	path, err := c.notifyPath()
	if err != nil {
		t.Fatal(err)
	}

	// A first read of a record the model has never read is the whole read.
	seed := make([]notifyRecord, 0, 20)
	for i := 0; i < 20; i++ {
		seed = append(seed, notifyRecord{
			Kind: "outcome", TS: journal.NowUTC(), RunID: "CDT-8900",
			HaltSeq: int64(i + 1), Delivered: true,
		})
	}
	if err := appendJSONL(path, seed); err != nil {
		t.Fatal(err)
	}
	full := cdt897Measure(t, eng, c, func() {
		if _, err := c.Halts(ctx); err != nil {
			t.Fatalf("halts: %v", err)
		}
	})
	if full.bytes != int(fileSize(path)) {
		t.Errorf("the cold read of a %d-byte record read %d bytes — SPEC-062 ### CDT-897 AC2: "+
			"the first read is the whole record", fileSize(path), full.bytes)
	}

	// An unchanged record costs no read of it at all.
	unchanged := cdt897Measure(t, eng, c, func() {
		if _, err := c.Halts(ctx); err != nil {
			t.Fatalf("halts: %v", err)
		}
	})
	if unchanged.bytes != 0 {
		t.Errorf("an unchanged record cost %d bytes: SPEC-062 ### CDT-897 AC1/AC2",
			unchanged.bytes)
	}

	// One appended line parses only its own bytes.
	line := notifyRecord{
		Kind: "outcome", TS: journal.NowUTC(), RunID: "r1", HaltSeq: 3, Delivered: true,
	}
	before := fileSize(path)
	if err := appendJSONL(path, []notifyRecord{line}); err != nil {
		t.Fatal(err)
	}
	appended := fileSize(path) - before
	tail := cdt897Measure(t, eng, c, func() {
		halts, err := c.Halts(ctx)
		if err != nil {
			t.Fatalf("halts after the append: %v", err)
		}
		if !haltNotified(halts, "r1", 3) {
			t.Errorf("the delivered outcome did not stand in the next serve: %+v", halts)
		}
	})
	t.Logf("the append grew the record by %d bytes; the next read read %d bytes of a "+
		"%d-byte record", appended, tail.bytes, fileSize(path))
	if tail.bytes != int(appended) {
		t.Errorf("the read after an append parsed %d bytes, want the %d bytes appended — "+
			"SPEC-062 ### CDT-897 AC2: only the bytes past the last-read offset",
			tail.bytes, appended)
	}

	// A record that shrank is read again from 0, and the lines it no longer
	// carries move the answer. The truncation lands on `before` — the size the
	// record had before the append — so it removes exactly the appended line and
	// leaves the fixture's other lines whole.
	if err := os.Truncate(path, before); err != nil {
		t.Fatal(err)
	}
	after := cdt897Measure(t, eng, c, func() {
		halts, err := c.Halts(ctx)
		if err != nil {
			t.Fatalf("halts after the truncation: %v", err)
		}
		if haltNotified(halts, "r1", 3) {
			t.Errorf("the truncated record still answers the line it no longer carries: %+v",
				halts)
		}
	})
	t.Logf("the truncation left %d bytes; the read that proved it read %d bytes",
		fileSize(path), after.bytes)
	if after.bytes != int(fileSize(path)) {
		t.Errorf("a shrunk record read %d bytes, want the whole %d-byte record from offset 0 — "+
			"SPEC-062 ### CDT-897 AC2", after.bytes, fileSize(path))
	}
}

// AC2: the model rolls forward over the record's FIRST append. A record that
// does not exist yet is the empty record read to offset 0, so the pair the scan
// appends to create it moves the memo as any other append does, and the very
// next serve sees the delivered outcome with no read of the record. (The
// incident's record started empty on a fresh box, and every serve after the
// first page re-read the record from 0 — the append the tail must honor.)
func TestCDT897FirstPageRecordAppendRollsTheModel(t *testing.T) {
	eng := newEngine(t)
	seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "stopped by the operator")
	c := cdt897Chief(t, eng, &fakePhone{})
	ctx := context.Background()
	path := haltsRecordPath(t, c)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the fixture starts with a page record (%v): the first-append proof needs none",
			err)
	}

	// The scan is the record's first writer: it reads a record that is not
	// there, pages the halt through the channel, and appends the pair that
	// creates the record.
	halts, err := c.ScanHalts(ctx)
	if err != nil {
		t.Fatalf("the first scan: %v", err)
	}
	if len(halts) != 1 || !halts[0].Notified {
		t.Fatalf("the first scan reported %+v: the page must land and report Notified", halts)
	}
	cost := cdt897Measure(t, eng, c, func() {
		halts, err = c.Halts(ctx)
		if err != nil {
			t.Fatalf("halts: %v", err)
		}
	})
	t.Logf("the record's first append grew it to %d bytes; the next serve read %d of them",
		fileSize(path), cost.bytes)
	if !haltNotified(halts, "r1", halts[0].Seq) {
		t.Errorf("the delivered outcome of the record's first append did not stand in the "+
			"next serve: %+v", halts)
	}
	if cost.bytes != 0 {
		t.Errorf("the serve after the record's first append read %d bytes of it, want 0 — "+
			"SPEC-062 ### CDT-897 AC2: the model updates on every page-record append, the "+
			"append that creates the record included", cost.bytes)
	}
}

// AC3: with every halt's page closed delivered and one active run, a full Watch
// pass (every scan) over an unchanged journal reads the read model only: 0
// decoded rows, 0 page-record bytes, and no AllEvents and no per-run full event
// read at all. The supervisor arm drives the poll loop — 20 ticks of the
// machine's state read, the same read the shipped resident supervisor takes every
// agent.pollInterval (the CDT-892 AC2 proof is the one that runs that loop over a
// real child). The AC assertions are the spec's own: rows, record bytes, and the
// reads a pass may not make.
func TestCDT897WatchPassAndPollTickReadNothing(t *testing.T) {
	eng, _ := cdt897JournalSource(t, cdt897Incident)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}},
		WithTickets(&fakeTickets{slug: "cdt897-ac3"}),
		WithModelMap(&fakeModels{model: "sonnet", source: "map"}),
		WithPhone(&fakePhone{}),
		WithReport(io.Discard))
	c.gitRun = func(context.Context, string, ...string) (string, error) { return "", nil }
	// The model server answers up: the outage pass finds nothing, so the watch
	// measures its steady-state reading cost and writes no row.
	c.ModelProbe = func(context.Context, string) ModelAnswer {
		return ModelAnswer{Up: true, Detail: "the probe answers up"}
	}
	ctx := context.Background()
	foldClockAt(c)

	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm board: %v", err)
	}
	running := servedRunningIDs(t, c, ctx)
	if len(running) < cdt897AC1Active {
		t.Fatalf("the board leaves %d runs running, AC1 names at least %d",
			len(running), cdt897AC1Active)
	}
	seedActiveLeases(t, eng, running)
	if n := cdt897DeliverPages(t, c); n < cdt897AC1Halts {
		t.Fatalf("the fixture closed %d pages, AC1 names at least %d", n, cdt897AC1Halts)
	}
	// The tail the record and the leases just grew: one pass adopts it, and the
	// measured pass starts from the warm model.
	if _, err := c.Runs(ctx); err != nil {
		t.Fatalf("warm after the leases: %v", err)
	}
	if _, err := c.ScanHalts(ctx); err != nil {
		t.Fatalf("warm halts: %v", err)
	}
	seqBefore := journalMaxSeq(t, eng)

	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var cost cdt897Cost
	go func() {
		defer close(done)
		cost = cdt897Measure(t, eng, c, func() { c.Watch(watchCtx, 20*time.Millisecond) })
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	t.Logf("full watch pass over the delivered journal: %d journal rows over %d reads, "+
		"%d page-record bytes", cost.rows.total, cost.reads, cost.bytes)
	if cost.rows.total != 0 || cost.reads != 0 {
		t.Errorf("the watch pass decoded %d journal rows over %d reads: %v — SPEC-062 "+
			"### CDT-897 AC3: every scan reads the model, and the loop calls neither "+
			"AllEvents nor a per-run full event read",
			cost.rows.total, cost.reads, cost.rows.byRun)
	}
	if cost.bytes != 0 {
		t.Errorf("the watch pass read %d bytes of the page record — SPEC-062 ### CDT-897 AC3: "+
			"a page closed delivered is no reason to read the record", cost.bytes)
	}

	// The supervisor's poll loop over the runs the journal leaves running: the
	// machine's state read a resident supervisor takes every 100 ms, driven
	// across ticks — the loop's cadence, not one call. The loop's first read of
	// a run folds its rows; every measured tick after that must cost nothing.
	machines := pollMachines(t, eng, running)
	// The tick the loop is warm against: the first read of a run folds its rows
	// and caches the replay, every later tick validates that replay by the run's
	// seq. Measuring without it counts the loop's own cold fold, not its
	// steady-state reading.
	pollTicks(t, machines, 1)()
	cost = cdt897Measure(t, eng, c, pollTicks(t, machines, 20))
	t.Logf("20 supervisor poll ticks over %d active runs: %d journal rows over %d reads, "+
		"%d page-record bytes", len(machines), cost.rows.total, cost.reads, cost.bytes)
	if cost.rows.total != 0 || cost.reads != 0 {
		t.Errorf("the supervisor poll loop decoded %d journal rows over %d reads: %v — "+
			"SPEC-062 ### CDT-897 AC3", cost.rows.total, cost.reads, cost.rows.byRun)
	}
	if cost.bytes != 0 {
		t.Errorf("the supervisor poll tick read %d page-record bytes — SPEC-062 ### CDT-897 AC3",
			cost.bytes)
	}
	if seqAfter := journalMaxSeq(t, eng); seqAfter != seqBefore {
		t.Errorf("the passes moved the seq high-water %d → %d: a pass that found nothing "+
			"wrote a row, so the read count is not an unchanged journal's",
			seqBefore, seqAfter)
	}
}

// AC2: a memo an outside append moved out from under the board is dropped, never
// served. The window is real: `refreshBoard` reads the seq high-water, an outside
// process appends a halt row before the serve proves its memo against the seq,
// and the memo is stored from the board that never saw that row. Keyed on the seq
// alone the next serve hits that memo — the seq no longer moves — and hides the
// halt until the append after it. The memo carries the board's own cursor beside
// the seq, so the next serve re-folds and the halt stands: the fail-safe
// direction is clear-the-memo, never a stale set.
func TestCDT897HaltMemoDropsOnAnExternalAppend(t *testing.T) {
	h := newCDT897Harness(t, cdt897Incident, &fakePhone{})
	ctx := context.Background()
	if _, err := h.chef.Halts(ctx); err != nil { // warm
		t.Fatalf("warm halts: %v", err)
	}
	stale, staleCursor, ok := h.chef.foldHaltRows()
	if !ok {
		t.Fatal("the board carries no halt fold")
	}
	running := servedRunningIDs(t, h.chef, ctx)
	if len(running) == 0 {
		t.Fatal("the journal leaves no run running")
	}
	victim := running[0]

	// The outside writer: a second engine on the same journal appends a halt row
	// to a run the board carries and moves the seq high-water. The serving
	// engine's commit hook never sees it.
	outside, err := journal.OpenPath(ctx, h.eng.Path())
	if err != nil {
		t.Fatalf("open the outside writer: %v", err)
	}
	t.Cleanup(func() { _ = outside.Close() })
	appendRunEvent(t, outside, victim, journal.KindRunHalted,
		journal.HaltPayload{Reason: run.ReasonOperatorHalt,
			Detail: "an outside process stopped it", RetryBudget: 2, RetryRemaining: 2})

	// The memo the racy serve leaves behind: the seq the outside append moved,
	// proved over the board that had not adopted it (cursor staleCursor). The
	// model's own seq high-water is the moved one too — that is the state the
	// racy serve ends in, and the reason the next serve's seq check alone finds
	// nothing to clear.
	moved := journalMaxSeq(t, h.eng)
	h.chef.rm.mu.Lock()
	h.chef.rm.journalSeq = moved
	h.chef.rm.seqKnown = true
	h.chef.rm.halts = &haltMemo{seq: moved, cursor: staleCursor, rows: stale}
	h.chef.rm.mu.Unlock()

	halts, err := h.chef.Halts(ctx)
	if err != nil {
		t.Fatalf("halts after the outside append: %v", err)
	}
	if !hasHalt(halts, victim) {
		t.Errorf("the halt an outside process appended is hidden by a memo the board moved "+
			"past (served %d rows): SPEC-062 ### CDT-897 AC2 — the model updates on every "+
			"committed journal append", len(halts))
	}
	h.chef.rm.mu.Lock()
	memo := h.chef.rm.halts
	var memoCursor int64
	if memo != nil {
		memoCursor = memo.cursor
	}
	h.chef.rm.mu.Unlock()
	if memoCursor != h.chef.boardCursor() {
		t.Errorf("the serve left a halt memo proved against cursor %d while the board stands "+
			"at %d", memoCursor, h.chef.boardCursor())
	}
}

// pageAttempt answers the attempt stamp the model carries for one halt, and
// whether it carries an outcome for it at all — the reading the cadence judges.
func (c *Chief) pageAttempt(key notifyKey) (time.Time, bool) {
	memo := c.pageMemo()
	if memo == nil {
		return time.Time{}, false
	}
	outcome, ok := memo.last[key]
	return outcome.ts, ok
}

// cdt897FailingPhone is the standing channel failure the 2026-12-22 incident
// showed: every page fails with the same error.
type cdt897FailingPhone struct {
	mu    sync.Mutex
	pages []string
}

func (p *cdt897FailingPhone) Page(_ context.Context, runID, message string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pages = append(p.pages, runID+"\x00"+message)
	return &cdt897ChannelError{}
}

// cdt897Chief is newTestChief for a phone that is not the shared *fakePhone:
// AC4 needs a channel whose failure text never changes.
func cdt897Chief(t *testing.T, eng *journal.Engine, phone Phone) *Chief {
	t.Helper()
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(phone))
	c.StartWait = 5 * time.Second
	return c
}

// cdt897ChannelError is one channel's standing refusal: the same words every
// time, which is what makes the outcome unchanged.
type cdt897ChannelError struct{}

func (e *cdt897ChannelError) Error() string { return "intercom: no session id" }

func (p *cdt897FailingPhone) count() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]int{}
	for _, page := range p.pages {
		runID := page
		if i := strings.IndexByte(page, 0); i >= 0 {
			runID = page[:i]
		}
		out[runID]++
	}
	return out
}

// AC4: 54 undelivered halts and a failing channel, over a 55 s window of 12
// watch ticks 5 s apart on the injected clock: each halt is paged once, the
// record grows by at most two lines per halt, and no halt is retried before the
// 60 s bound. The retry that the bound admits pages again and appends nothing:
// the outcome is unchanged.
//
// The proof drives `ScanHalts` — the halt pass one `Watch` tick runs, on the
// watch's 5 s cadence — on the injected clock, which is where the cadence lives:
// the loop's own ticker is wall-clock and the bound is judged by `c.now()`, so
// the tick the spec counts is this pass at these instants. `TestCDT897WatchPass-
// AndPollTickReadNothing` is the proof that drives the shipped `Watch` loop.
func TestCDT897PageRetryIsBounded(t *testing.T) {
	eng := newEngine(t)
	counts := generateIncidentJournal(t, eng, cdt897RetryIncident)
	if counts.Halts < cdt897AC1Halts {
		t.Fatalf("the fixture journal carries %d halts, AC4 names %d", counts.Halts, 54)
	}
	phone := &cdt897FailingPhone{}
	c := cdt897Chief(t, eng, phone)
	start := time.Now().UTC()
	clock := start
	c.Now = func() time.Time { return clock }
	ctx := context.Background()

	halts, err := c.ScanHalts(ctx)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(halts) != counts.Halts {
		t.Fatalf("the scan reported %d halts, the journal carries %d", len(halts), counts.Halts)
	}
	for _, tick := range []int{5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55} {
		clock = start.Add(time.Duration(tick) * time.Second)
		if _, err := c.ScanHalts(ctx); err != nil {
			t.Fatalf("tick %ds: %v", tick, err)
		}
	}

	perRun := phone.count()
	lines := notifyLinesByHalt(t, c)
	for _, h := range halts {
		if n := perRun[h.RunID]; n != 1 {
			t.Errorf("halt %s was paged %d times in the 55 s window, want once — SPEC-062 "+
				"### CDT-897 AC4: an unchanged failing page retries at most once per 60 s",
				h.RunID, n)
		}
		if n := lines[notifyKey{RunID: h.RunID, Seq: h.Seq}]; n > 2 {
			t.Errorf("the record grew %d lines for halt %s in the 55 s window, want at most two — "+
				"SPEC-062 ### CDT-897 AC4", n, h.RunID)
		}
	}
	if got := len(perRun); got != len(halts) {
		t.Errorf("the scan paged %d runs, the journal carries %d halts", got, len(halts))
	}

	// A pass with no page due calls the channel nothing and reads no byte of
	// the record.
	before := phone.count()
	clock = start.Add(58 * time.Second)
	cost := cdt897Measure(t, eng, c, func() {
		if _, err := c.ScanHalts(ctx); err != nil {
			t.Fatalf("undue pass: %v", err)
		}
	})
	if got := len(phone.count()); got != len(before) {
		t.Errorf("a pass with no page due paged %d runs, want the %d of the first pass — "+
			"SPEC-062 ### CDT-897 AC4: Page 0 times on a pass with no page due",
			got, len(before))
	}
	for runID, n := range phone.count() {
		if n != before[runID] {
			t.Errorf("a pass with no page due paged run %s %d times (was %d) — SPEC-062 "+
				"### CDT-897 AC4", runID, n, before[runID])
		}
	}
	if cost.bytes != 0 {
		t.Errorf("a pass with no page due read %d page-record bytes, want 0 — SPEC-062 "+
			"### CDT-897 AC4: the record is unchanged, so nothing of it is read", cost.bytes)
	}

	// The bound admits the retry: the page goes out again, and the unchanged
	// outcome appends no record line.
	clock = start.Add(60 * time.Second)
	if _, err := c.ScanHalts(ctx); err != nil {
		t.Fatalf("the retry scan: %v", err)
	}
	for _, h := range halts {
		if n := phone.count()[h.RunID]; n != 2 {
			t.Errorf("halt %s was paged %d times at the 60 s bound, want the retry — "+
				"SPEC-062 ### CDT-897 AC4: at-least-once, bounded at 60 s", h.RunID, n)
		}
		if n := notifyLinesByHalt(t, c)[notifyKey{RunID: h.RunID, Seq: h.Seq}]; n > 2 {
			t.Errorf("the record grew %d lines for halt %s across the retry, want the two of "+
				"the first attempt — SPEC-062 ### CDT-897 AC4: an unchanged outcome appends "+
				"no line", n, h.RunID)
		}
	}
}

// notifyLinesByHalt counts the record's lines per halt — the growth AC4 bounds.
func notifyLinesByHalt(t *testing.T, c *Chief) map[notifyKey]int {
	t.Helper()
	path, err := c.notifyPath()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	out := map[notifyKey]int{}
	for _, line := range splitJSONLLines(string(raw)) {
		var rec notifyRecord
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		out[notifyKey{RunID: rec.RunID, Seq: rec.HaltSeq}]++
	}
	return out
}

// haltNotified reports whether one halt row of the report carries the flag.
func haltNotified(halts []HaltReport, runID string, seq int64) bool {
	for _, h := range halts {
		if h.RunID == runID && h.Seq == seq {
			return h.Notified
		}
	}
	return false
}

// haltsRecordPath is the page record's path — the file the proofs seed, tail,
// and count lines of.
func haltsRecordPath(t *testing.T, c *Chief) string {
	t.Helper()
	path, err := c.notifyPath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// cdt897JSONGet is the harness's typed GET, kept for the p95 proof's warm-up.
func (h *cdt897Harness) warmGet(path string) {
	h.t.Helper()
	resp, err := http.Get(h.url + path)
	if err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET %s answered %d, want 200", path, resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
}
