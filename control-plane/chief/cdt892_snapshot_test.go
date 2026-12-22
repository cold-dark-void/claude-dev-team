package chief

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The CDT-892 terminal-run snapshot proofs (SPEC-062 ### CDT-892 AC5).
//
// A run the journal closed is finished; replaying its rows on every cold start
// is the cost the snapshot store removes. These proofs pin the store's
// contract: a terminal run is served from its seq-matched snapshot with no
// replay of its rows, a corrupt, missing, or seq-mismatched snapshot rebuilds
// from the full fold, and the store adds, deletes, and updates no journal row
// (ADR 0001; the closed event-kind set and schema_version stand).

// cdt892TerminalRun is a run gateIncident leaves completed and the snapshot
// store therefore covers.
func cdt892TerminalRun() string { return incidentRunID(4) }

// foldClockAt pins a chief to a fixed clock so a served read and the full-fold
// reference (fullBoardRows) judge the quiet reading at one instant: the journal's
// rows are stamped at generation time, so the real clock can flip a running run
// across its no-progress bound between the two reads.
func foldClockAt(c *Chief) {
	clock := time.Now().UTC()
	c.Now = func() time.Time { return clock }
}

// serveSnapshots warms a chief so its board folds and stores the terminal
// runs' snapshots.
func serveSnapshots(t *testing.T, c *Chief) {
	t.Helper()
	if _, err := c.Runs(context.Background()); err != nil {
		t.Fatalf("warm serve: %v", err)
	}
}

// warmQueueSlots warms the queue's own slot cache on a chief. The queue folds
// the whole journal on its first Slots read (its cursor cache, SPEC-055), which
// decodes every run's rows to compute the holds — a cost the board read model
// (SPEC-062 AC5) does not own. Warming it isolates AC5's claim: the board fold
// reads 0 rows for a run the snapshot store covers.
func warmQueueSlots(t *testing.T, c *Chief) {
	t.Helper()
	if _, err := c.Queue.Slots(context.Background()); err != nil {
		t.Fatalf("warm queue slots: %v", err)
	}
}

// AC5: a fresh chief serves a compacted terminal run with no replay of its
// rows, and every served answer — the board, the halts, the detail set, and one
// run's detail through the route — equals the full fold on the same clock.
func TestCDT892FreshChiefServesCompactedRunWithNoRows(t *testing.T) {
	eng := newEngine(t)
	generateIncidentJournal(t, eng, gateIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "snap"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	serveSnapshots(t, c)

	terminal := cdt892TerminalRun()
	path, err := c.snapshotPathFor(terminal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the store holds no snapshot for the terminal run %s: %v", terminal, err)
	}

	// A fresh chief over the same journal: its first serve is the cold build.
	c2 := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "snap"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	// Warm the queue's own slot cache first: its first Slots read folds the
	// whole journal to compute the holds (SPEC-055 cursor), a cost the board
	// read model does not own. AC5 is about the board fold, measured next.
	warmQueueSlots(t, c2)
	var rows decodedRows
	ctx := context.Background()
	// One clock for the served row and the full-fold reference (foldClockAt).
	foldClockAt(c2)
	rows = readRows(t, eng, func() {
		if _, err := c2.Runs(ctx); err != nil {
			t.Fatalf("cold build: %v", err)
		}
	})
	if rows.byRun[terminal] != 0 {
		t.Errorf("the cold build decoded %d rows of the compacted terminal run %s: %v — "+
			"SPEC-062 AC5: a run the store covers at its newest seq serves with no replay",
			rows.byRun[terminal], terminal, rows.byRun)
	}
	served, err := c2.Runs(ctx)
	if err != nil {
		t.Fatalf("cold serve: %v", err)
	}
	want := fullBoardRows(t, c2)
	if len(served) != len(want) {
		t.Fatalf("cold build served %d rows, want %d", len(served), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(served[i], want[i]) {
			t.Errorf("cold build row %d differs:\n served %+v\n  want %+v", i, served[i], want[i])
			break
		}
	}

	// AC5 (round 2): the fresh chief's proof covers every served surface, not the
	// board alone. The run picked for the detail is the compacted terminal run the
	// store served with no row, so its detail is the answer a snapshot build
	// ships. One clock (foldClockAt) judges the served read and the full fold.
	servedHalts, err := c2.Halts(ctx)
	if err != nil {
		t.Fatalf("cold halts: %v", err)
	}
	servedDetails, err := c2.Details(ctx)
	if err != nil {
		t.Fatalf("cold details: %v", err)
	}
	servedOne, err := c2.Detail(ctx, terminal)
	if err != nil {
		t.Fatalf("cold detail %s: %v", terminal, err)
	}
	servedOneJSON := cdt892RouteJSON(t, c2, "/v1/runs/"+terminal)

	// The reference: the pre-fix reader, every cached answer dropped.
	fullFoldReset(t, c2)
	fullHalts := fullHaltRows(t, c2)
	if len(servedHalts) != len(fullHalts) {
		t.Fatalf("cold build served %d halts, want %d", len(servedHalts), len(fullHalts))
	}
	for i := range fullHalts {
		if servedHalts[i] != fullHalts[i] {
			t.Errorf("halt %d = %+v, want the full fold's %+v", i, servedHalts[i], fullHalts[i])
		}
	}
	wantDetails := fullDetailRows(t, c2)
	if len(servedDetails) != len(wantDetails) {
		t.Fatalf("cold build served %d details, want %d", len(servedDetails), len(wantDetails))
	}
	for i := range wantDetails {
		if !reflect.DeepEqual(servedDetails[i], wantDetails[i]) {
			t.Errorf("cold build detail %d differs:\n served %+v\n  want %+v",
				i, servedDetails[i], wantDetails[i])
			break
		}
	}
	fullOne, ok := findDetail(wantDetails, terminal)
	if !ok {
		t.Fatalf("the full-fold detail set carries no %s", terminal)
	}
	if !reflect.DeepEqual(servedOne, fullOne) {
		t.Errorf("Detail %s differs:\n served %+v\n  want %+v", terminal, servedOne, fullOne)
	}
	// The route's own JSON for the same run: one marshal, so every served field
	// of GET /v1/runs/{id} is compared — the row, the premise, the title, the
	// host, the caps, the corrections.
	fullJSON, err := json.Marshal(fullOne)
	if err != nil {
		t.Fatal(err)
	}
	var wantOneJSON map[string]any
	if err := json.Unmarshal(fullJSON, &wantOneJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(servedOneJSON, wantOneJSON) {
		t.Errorf("GET /v1/runs/%s differs from the full fold:\n served %v\n  want %v",
			terminal, servedOneJSON, wantOneJSON)
	}
}

// AC5: a corrupt snapshot is no answer — the run rebuilds from its full fold.
func TestCDT892CorruptSnapshotRebuildsFromFold(t *testing.T) {
	eng := newEngine(t)
	generateIncidentJournal(t, eng, gateIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "snap"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	serveSnapshots(t, c)

	terminal := cdt892TerminalRun()
	path, err := c.snapshotPathFor(terminal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{ not a snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}

	c2 := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "snap"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	foldClockAt(c2)
	ctx := context.Background()
	served, err := c2.Runs(ctx)
	if err != nil {
		t.Fatalf("cold build over a corrupt snapshot: %v", err)
	}
	var row RunStatus
	for _, rs := range served {
		if rs.RunID == terminal {
			row = rs
		}
	}
	if row.RunID == "" || row.State != "completed" {
		t.Fatalf("the corrupt snapshot served %+v, want the completed run rebuilt from its fold", row)
	}
	if want := fullBoardRows(t, c2); !sameBoard(served, want) {
		t.Error("the rebuild over a corrupt snapshot is not the full fold")
	}
}

// AC5: a missing snapshot store is no answer — every run rebuilds from its fold.
func TestCDT892MissingSnapshotRebuildsFromFold(t *testing.T) {
	eng := newEngine(t)
	generateIncidentJournal(t, eng, gateIncident)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "snap"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	serveSnapshots(t, c)

	// Delete the whole store directory: a supported operation, the derived-rebuild
	// rule — it changes no answer, only the cost of the next cold build.
	root, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root + "/" + snapshotRelDir); err != nil {
		t.Fatal(err)
	}

	c2 := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}})
	foldClockAt(c2)
	ctx := context.Background()
	served, err := c2.Runs(ctx)
	if err != nil {
		t.Fatalf("cold build over a missing store: %v", err)
	}
	want := fullBoardRows(t, c2)
	if !sameBoard(served, want) {
		t.Errorf("the rebuild over a missing store is not the full fold (%d vs %d rows)",
			len(served), len(want))
	}
}

// AC5: the store writes no journal row — the seq high-water, the row count, and
// schema_version stand across a serve that stores snapshots.
func TestCDT892SnapshotWritesNoJournalRows(t *testing.T) {
	eng := newEngine(t)
	generateIncidentJournal(t, eng, gateIncident)
	ctx := context.Background()

	seqBefore, err := journal.MaxSeq(ctx, eng)
	if err != nil {
		t.Fatal(err)
	}
	countBefore := totalEvents(t, eng)
	schemaBefore := schemaVersion(t, eng)

	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "snap"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	serveSnapshots(t, c)

	seqAfter, _ := journal.MaxSeq(ctx, eng)
	countAfter := totalEvents(t, eng)
	schemaAfter := schemaVersion(t, eng)
	if seqAfter != seqBefore {
		t.Errorf("seq high-water moved %d → %d: the snapshot store added a journal row", seqBefore, seqAfter)
	}
	if countAfter != countBefore {
		t.Errorf("event rows moved %d → %d: the snapshot store added, deleted, or updated a row",
			countBefore, countAfter)
	}
	if schemaAfter != schemaBefore {
		t.Errorf("schema_version moved %q → %q: SPEC-062 AC5 keeps it unchanged", schemaBefore, schemaAfter)
	}
}

// --- helpers ---------------------------------------------------------------

// sameBoard reports two board reads as equal by field.
func sameBoard(a, b []RunStatus) bool { return reflect.DeepEqual(a, b) }

// totalEvents counts every row in the journal.
func totalEvents(t *testing.T, eng *journal.Engine) int {
	t.Helper()
	var n int
	row, err := eng.QueryRow(context.Background(), `SELECT COUNT(*) FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	if err := row.Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// schemaVersion reads journal_meta's schema_version.
func schemaVersion(t *testing.T, eng *journal.Engine) string {
	t.Helper()
	var v string
	row, err := eng.QueryRow(context.Background(),
		`SELECT value FROM journal_meta WHERE key = 'schema_version'`)
	if err != nil {
		t.Fatal(err)
	}
	if err := row.Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
