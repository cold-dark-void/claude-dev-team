package chief

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The CDT-892 journal source (SPEC-062 ### CDT-892 AC1).
//
// AC1 reads "a read-only copy of the 2026-12-21 box journal (at least 48 runs,
// 3 active; when CDT892_RUN_DB names no copy, the proof generates the incident
// shape)". This is the one seam both paths run through: a proof that names the
// copy and a proof that generates the shape read the same journal type and
// assert the same floor, so a green proof always says which journal it measured.
//
// The named journal is only read: CDT892_RUN_DB is copied into the harness's own
// temp record root before the engine opens anything, and the copy refuses a
// source whose size or mtime moved. No proof points the engine at the live
// record (AC1's "work on a copy for timings", AC5's "no journal row is
// rewritten").

const (
	// cdt892AC1Runs and cdt892AC1Active are AC1's stated floor.
	cdt892AC1Runs   = 48
	cdt892AC1Active = 3
	// cdt892AC1HeavyRow is AC1's "three progress-heavy active runs of >= 15,000
	// rows" bound, the per-run row count that makes a fold expensive.
	cdt892AC1HeavyRow = 15000
	// cdt892AC1Stall is the stall limit the copy path pins: the named journal was
	// folded by a chiefd whose node resolved DEVTEAM_STALL_LIMIT=270 (the shipped
	// default). A scan proof that reads the copy under a 1 s limit calls every
	// running run stalled — a halt the live node never took.
	cdt892AC1Stall = "270"
)

// cdt892JournalSource opens the AC1 journal in a temp record root and answers its
// engine and its measured counts: the generated incident shape when
// CDT892_RUN_DB names nothing, the copy when it names a journal.
func cdt892JournalSource(t *testing.T, spec incidentJournal) (*journal.Engine, genCounts) {
	t.Helper()
	return cdt892JournalSourceStall(t, spec, "")
}

// cdt892JournalCopy is the copy arm of the incident-journal source, shared by
// every lane that names a read-only journal copy in its own env var
// (CDT892_RUN_DB, CDT897_RUN_DB). The named journal is only read: it is copied
// into the proof's own temp record root before any engine opens anything, and
// the copy refuses a source whose size or mtime moved. A false is the generated
// path — the env names no copy — and the caller generates the shape.
func cdt892JournalCopy(t *testing.T, env, stall string) (*journal.Engine, cdt892ShapeCounts, bool) {
	t.Helper()
	src := strings.TrimSpace(os.Getenv(env))
	if src == "" {
		return nil, cdt892ShapeCounts{}, false
	}
	if st, err := os.Stat(src); err != nil || st.IsDir() {
		t.Fatalf("%s names %s, which is no readable journal: %v", env, src, err)
	}
	dir := t.TempDir()
	dst := filepath.Join(dir, "run.db")
	copyJournalTo(t, src, dst)
	t.Setenv("DEVTEAM_MROOT", dir)
	t.Setenv("DEVTEAM_RUN_DB", dst)
	t.Setenv("DEVTEAM_RUNNER", "native")
	t.Setenv("DEVTEAM_STALL_LIMIT", firstNonEmpty(stall, cdt892AC1Stall))
	eng, err := journal.OpenPath(context.Background(), dst)
	if err != nil {
		t.Fatalf("open the copy of %s: %v", src, err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	counts := cdt892ReadShape(t, eng)
	t.Logf("AC1 source: a copy of %s (%d bytes) — the named journal is only read, the copy is at %s",
		src, fileSize(src), dst)
	t.Logf("AC1 shape of the copy: %d events, %d runs, %d progress-heavy (>= %d rows), "+
		"%d active, %d halted", counts.Events, counts.Big+counts.Runs, counts.Big,
		cdt892AC1HeavyRow, counts.Active, counts.Halts)
	return eng, counts, true
}

// cdt892JournalSourceStall is cdt892JournalSource with the stall limit pinned on
// the harness: a scan proof names the limit the incident is judged under.
func cdt892JournalSourceStall(t *testing.T, spec incidentJournal, stall string) (
	*journal.Engine, genCounts) {
	t.Helper()
	if eng, counts, copied := cdt892JournalCopy(t, "CDT892_RUN_DB", stall); copied {
		if counts.Runs < cdt892AC1Runs {
			t.Fatalf("the copy of %s answers %d runs, AC1 asks at least %d — name a journal of "+
				"the incident shape in CDT892_RUN_DB",
				strings.TrimSpace(os.Getenv("CDT892_RUN_DB")), counts.Runs, cdt892AC1Runs)
		}
		if counts.Active < cdt892AC1Active {
			t.Fatalf("the copy of %s answers %d active runs, AC1 asks at least %d",
				strings.TrimSpace(os.Getenv("CDT892_RUN_DB")), counts.Active, cdt892AC1Active)
		}
		return eng, counts.genCounts
	}
	eng := newEngine(t)
	if stall != "" {
		t.Setenv("DEVTEAM_STALL_LIMIT", stall)
	}
	// The shape AC1 names, asserted rather than commented: three
	// progress-heavy runs at AC1's row bound, every heavy run among the
	// active ones (the generator leaves the first spec.Active runs running,
	// so Active must cover BigRuns), and the counts the generator wrote.
	if spec.BigRuns != cdt892AC1Active {
		t.Fatalf("the spec names %d progress-heavy runs, AC1 names %d",
			spec.BigRuns, cdt892AC1Active)
	}
	if spec.BigEvents < cdt892AC1HeavyRow {
		t.Fatalf("the spec's heavy runs carry %d rows each, AC1's bound is at least %d",
			spec.BigEvents, cdt892AC1HeavyRow)
	}
	if spec.Active < spec.BigRuns {
		t.Fatalf("the spec leaves %d runs active with %d heavy runs: the generator leaves "+
			"the first Active runs running, so a heavy run outside that set is not active",
			spec.Active, spec.BigRuns)
	}
	counts := generateIncidentJournal(t, eng, spec)
	if counts.Big != spec.BigRuns {
		t.Fatalf("generated %d deep runs, want the %d the spec names", counts.Big, spec.BigRuns)
	}
	if counts.Active != spec.Active {
		t.Fatalf("generated %d active runs, want %d", counts.Active, spec.Active)
	}
	ac1HeavyRunsStandAsSpecified(t, eng, spec)
	t.Logf("AC1 source: the generated incident shape — %d events, %d runs, %d deep, "+
		"%d active, %d halted", counts.Events, spec.Runs, counts.Big, counts.Active, counts.Halts)
	return eng, counts
}

// cdt892ShapeCounts is genCounts plus the run count: the shape floor AC1 states
// in runs, which genCounts answers only through its deep/halted/active arms.
type cdt892ShapeCounts struct {
	genCounts
	Runs int
}

// cdt892ReadShape measures a journal's shape in four aggregates. It names no run
// and decodes no payload, so measuring the shape is not a read of the rows a
// proof is timing.
func cdt892ReadShape(t *testing.T, eng *journal.Engine) cdt892ShapeCounts {
	t.Helper()
	var out cdt892ShapeCounts
	scanShapeRow(t, eng, `SELECT count(*) FROM events`, &out.Events)
	scanShapeRow(t, eng, `SELECT count(DISTINCT run_id) FROM events`, &out.Runs)
	// Active: the newest row of a run is a liveness row — the run the journal
	// still calls running, claimed, or parked.
	scanShapeRow(t, eng, `
		SELECT count(*) FROM (
			SELECT run_id,
			       (SELECT kind FROM events e2 WHERE e2.run_id = e1.run_id
			         ORDER BY e2.seq DESC LIMIT 1) AS last
			  FROM events e1 GROUP BY run_id
		) WHERE last NOT IN ('run_completed', 'run_failed')`, &out.Active)
	// Halted: the run whose newest row is its halt — the board's halt surface.
	scanShapeRow(t, eng, `
		SELECT count(*) FROM (
			SELECT run_id,
			       (SELECT kind FROM events e2 WHERE e2.run_id = e1.run_id
			         ORDER BY e2.seq DESC LIMIT 1) AS last
			  FROM events e1 GROUP BY run_id
		) WHERE last = 'run_halted'`, &out.Halts)
	scanShapeRow(t, eng, `
		SELECT count(*) FROM (
			SELECT run_id, count(*) AS n FROM events
			 WHERE kind = 'run_progress' GROUP BY run_id
		) WHERE n >= ?`, &out.Big, cdt892AC1HeavyRow)
	return out
}

// ac1HeavyRunsStandAsSpecified reads the generated journal's heavy runs by name:
// the first spec.BigRuns runs, each at AC1's row bound and each still running.
// The generator leaves the first spec.Active runs running, so the shape matches
// AC1's "three progress-heavy active runs" only when Active covers BigRuns —
// read off the rows, not off the spec.
func ac1HeavyRunsStandAsSpecified(t *testing.T, eng *journal.Engine, spec incidentJournal) {
	t.Helper()
	for i := 0; i < spec.BigRuns; i++ {
		id := incidentRunID(i)
		var rows int
		scanShapeRow(t, eng, `SELECT count(*) FROM events WHERE run_id = ?`, &rows, id)
		if rows < cdt892AC1HeavyRow {
			t.Fatalf("the heavy run %s carries %d rows, AC1's bound is %d",
				id, rows, cdt892AC1HeavyRow)
		}
		var last string
		scanShapeRow(t, eng,
			`SELECT kind FROM events WHERE run_id = ? ORDER BY seq DESC LIMIT 1`, &last, id)
		if last == string(journal.KindRunCompleted) || last == string(journal.KindRunFailed) {
			t.Fatalf("the heavy run %s is terminal (%s): AC1's heavy runs are the active ones, "+
				"so spec.Active %d must cover spec.BigRuns %d", id, last, spec.Active, spec.BigRuns)
		}
	}
}

// scanShapeRow is one aggregate reading: QueryRow answers a row and an error.
func scanShapeRow(t *testing.T, eng *journal.Engine, query string, into any, args ...any) {
	t.Helper()
	row, err := eng.QueryRow(context.Background(), query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if err := row.Scan(into); err != nil {
		t.Fatalf("%s: scan: %v", query, err)
	}
}

// copyJournalTo streams the named journal into the harness's own file. The
// source is read, never opened by an engine: a journal is the set of files that
// name it, so the copy takes the `-wal` sidecar (a WAL journal keeps committed
// rows there until a checkpoint) and the `-shm` index beside the main file. The
// source's size and mtime are checked before and after, so a copy that wrote to,
// truncated, or checkpointed the named journal fails the proof.
func copyJournalTo(t *testing.T, src, dst string) {
	t.Helper()
	size, mod := fileSize(src), fileModTime(src)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := src + suffix
		raw, err := os.ReadFile(p)
		if err != nil {
			if suffix == "" {
				t.Fatalf("read the named journal %s: %v", p, err)
			}
			continue
		}
		if err := os.WriteFile(dst+suffix, raw, 0o600); err != nil {
			t.Fatalf("write the copy of %s: %v", p, err)
		}
	}
	if after, afterMod := fileSize(src), fileModTime(src); after != size || !afterMod.Equal(mod) {
		t.Fatalf("the copy moved the named journal %s: %d bytes → %d, mtime %s → %s — AC1 reads "+
			"a copy, never the live record", src, size, after, mod, afterMod)
	}
}

func fileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return st.Size()
}

func fileModTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// newCDT892Harness is a serving harness on the AC1 source — the copy when
// CDT892_RUN_DB names one, the generated incident shape when it names none. The
// port is httptest's own: loopback, ephemeral, never :8090.
func newCDT892Harness(t *testing.T, spec incidentJournal) *readCostHarness {
	t.Helper()
	eng, counts := cdt892JournalSource(t, spec)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt892"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	t.Logf("harness journal: %d events, %d progress-heavy, %d active, %d halted (%s)",
		counts.Events, counts.Big, counts.Active, counts.Halts, cdt892SourceName())
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &readCostHarness{t: t, spec: spec, eng: eng, chef: c, srv: srv, url: srv.URL}
}

// ac1FloorRows enforces AC1's run floor on the set a proof measured, so a
// timings proof cannot pass on a journal too small to be the incident.
func ac1FloorRows(t *testing.T, n int, what string) {
	t.Helper()
	if n < cdt892AC1Runs {
		t.Fatalf("%s = %d runs, AC1 asks at least %d", what, n, cdt892AC1Runs)
	}
}

// getJSON serves one GET through the harness's own client into a typed answer.
func getJSON(t *testing.T, h *readCostHarness, path string, into any) {
	t.Helper()
	resp, err := h.srv.Client().Get(h.url + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s answered %d, want 200", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		t.Fatalf("GET %s: decode: %v", path, err)
	}
}
