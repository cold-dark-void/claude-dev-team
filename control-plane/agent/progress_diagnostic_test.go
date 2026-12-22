package agent

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// refusingStore opens a journal in the live install's shape (SPEC-044 CDT-824):
// the pre-CDT-671 events CHECK, which refuses run_progress, stamped at this
// build's schema version so the open migrates nothing and every Machine.Progress
// write dies at SQLite. The fixture is the journal package's — the shipped shape
// of the drifted store, not a retyped copy of it.
func refusingStore(t *testing.T) *journal.Engine {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "run.db")
	t.Setenv("DEVTEAM_MROOT", dir)
	t.Setenv("DEVTEAM_RUN_DB", path)
	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	t.Setenv(EnvRunner, string(RunnerNative))

	ddl, err := os.ReadFile(filepath.Join("..", "journal", "testdata", "legacy-pre-cdt-671.sql"))
	if err != nil {
		t.Fatalf("read the drifted-store fixture: %v", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, string(ddl)); err != nil {
		_ = db.Close()
		t.Fatalf("apply the drifted schema: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind) VALUES ('2026-11-19T12:00:00Z', 'CDT-643', 'heartbeat')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed the drifted store: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind) VALUES ('2026-11-19T12:00:00Z', 'CDT-643', 'run_progress')`); err == nil {
		_ = db.Close()
		t.Fatal("the fixture store accepts run_progress — it is not the drifted shape")
	}
	// The stamp this build writes: the open sees a store it does not migrate, so
	// the refusal stands for the whole run (the live install after the CDT-824
	// build, before its driver restarts chiefd).
	if _, err := db.ExecContext(ctx,
		`UPDATE journal_meta SET value = ? WHERE key = 'schema_version'`, journal.SchemaVersion); err != nil {
		_ = db.Close()
		t.Fatalf("stamp the fixture: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	eng, err := journal.OpenPath(ctx, path)
	if err != nil {
		t.Fatalf("open the drifted journal: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// AC3 (SPEC-044 CDT-824): a Machine.Progress write the store refuses is surfaced,
// not swallowed. The supervision loop asks every 100 ms poll tick and the store
// refuses every one of them, so the note is keyed to change: one line, never one
// per tick. The run is never failed for it — the row is the CDT-671 AC2 progress
// reading and its death is the thing that must not be silent.
func TestProgressWriteRefusalIsSurfacedOnce(t *testing.T) {
	eng := refusingStore(t)
	runID := "CDT-824"
	var notes bytes.Buffer
	pc := &progressCapture{}
	a := &Agent{Runner: Native{Stdout: pc, Stderr: io.Discard}, Diagnostics: &notes}

	// The child streams one line and lives long enough for a dozen poll ticks.
	if err := a.Supervise(context.Background(), eng,
		startReq(runID, `printf 'hello\n'; sleep 1.2`)); err != nil {
		t.Fatalf("supervise: %v — a refused progress row is not a run failure", err)
	}

	if n := rowsByKind(t, eng, runID, journal.KindRunProgress); n != 0 {
		t.Errorf("run_progress rows = %d, want 0 — the fixture store refuses the kind", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want 1 — the run completed on its own terms", n)
	}
	ticks := 1200 / int(pollInterval/time.Millisecond)
	if got := strings.Count(notes.String(), "progress write refused"); got != 1 {
		t.Errorf("refusal notes = %d over about %d poll ticks, want 1: a persistently "+
			"refused write is noted once, never once per tick\nnotes:\n%s",
			got, ticks, notes.String())
	}
	if !strings.Contains(notes.String(), "agent: ") ||
		!strings.Contains(notes.String(), runID) {
		t.Errorf("note = %q, want the agent: shape naming the run", notes.String())
	}
}

// AC3, the reading half: a refused progress write returns the reading it was
// given, so the next tick retries it. Twenty refusals, one note, and the
// journal still carries no progress row.
func TestProgressWriteRefusalKeepsTheReading(t *testing.T) {
	eng := refusingStore(t)
	ctx := context.Background()
	runID := "CDT-824"
	owner := "node-agent-refusal-test"

	m := run.New(eng, runID)
	token, err := m.Claim(ctx, owner, "CDT-824", "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatalf("start: %v", err)
	}

	var notes bytes.Buffer
	pc := &progressCapture{}
	a := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard}, Diagnostics: &notes}
	epoch := a.registerRunner(runID, Native{Stdout: pc, Stderr: io.Discard})
	defer a.releaseRunner(runID, epoch)
	if _, err := pc.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}

	const journaled = ""
	live := &liveRun{}
	defer ClearLiveStamps(runID)
	for i := 0; i < 20; i++ {
		if got := a.journalProgress(ctx, m, token, runID, journaled, live, progressRowBound); got != journaled {
			t.Fatalf("call %d: reading = %q, want the unchanged %q — a refused write "+
				"keeps the reading so the next tick retries it", i, got, journaled)
		}
	}
	if n := strings.Count(notes.String(), "progress write refused"); n != 1 {
		t.Errorf("refusal notes = %d over 20 refused writes, want 1\nnotes:\n%s",
			n, notes.String())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunProgress); n != 0 {
		t.Errorf("run_progress rows = %d, want 0", n)
	}
}
