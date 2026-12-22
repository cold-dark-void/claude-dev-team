package journal

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func openTestEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := OpenPath(context.Background(), filepath.Join(t.TempDir(), "run.db"))
	if err != nil {
		t.Fatalf("OpenPath: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return e
}

func appendEvent(t *testing.T, e *Engine, runID string, kind Kind, payload any) Event {
	t.Helper()
	ev, err := NewEvent(runID, kind, payload)
	if err != nil {
		t.Fatalf("NewEvent(%s): %v", kind, err)
	}
	seq, err := e.Append(context.Background(), ev)
	if err != nil {
		t.Fatalf("Append(%s): %v", kind, err)
	}
	ev.Seq = seq
	return ev
}

// AC2: the path contract, and the rule that the journal is never memory.db.
func TestOpenPathContract(t *testing.T) {
	t.Run("default under MROOT", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv(EnvMROOT, root)
		t.Setenv(EnvRunDB, "")
		got, err := Resolve()
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		want := filepath.Join(root, ".claude", "runs", "run.db")
		if got != want {
			t.Fatalf("Resolve() = %q, want %q", got, want)
		}
	})

	t.Run("DEVTEAM_RUN_DB wins", func(t *testing.T) {
		dir := t.TempDir()
		custom := filepath.Join(dir, "elsewhere.db")
		t.Setenv(EnvRunDB, custom)
		got, err := Resolve()
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if got != custom {
			t.Fatalf("Resolve() = %q, want %q", got, custom)
		}
	})

	t.Run("parent directory is created on first open", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a", "b", "run.db")
		e, err := OpenPath(context.Background(), path)
		if err != nil {
			t.Fatalf("OpenPath: %v", err)
		}
		_ = e.Close()
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("journal file not created: %v", err)
		}
	})

	t.Run("memory.db is refused", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), ".claude", "memory", "memory.db")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPath(context.Background(), path); !errors.Is(err, ErrMemoryDB) {
			t.Fatalf("OpenPath(memory.db) err = %v, want ErrMemoryDB", err)
		}
	})

	t.Run("relative path opens at the working directory", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)
		e, err := OpenPath(context.Background(), filepath.Join("nested", "run.db"))
		if err != nil {
			t.Fatalf("OpenPath: %v", err)
		}
		_ = e.Close()
		if want := filepath.Join(root, "nested", "run.db"); e.Path() != want {
			t.Fatalf("Path() = %q, want %q", e.Path(), want)
		}
	})

	t.Run("relative path under .claude/memory is refused", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".claude", "memory"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(root)
		// The guard sees the raw string first; the path is made absolute before
		// the components are compared, so this is the memory store, not a journal.
		if _, err := OpenPath(context.Background(), ".claude/memory/run.db"); !errors.Is(err, ErrMemoryDB) {
			t.Fatalf(`OpenPath(".claude/memory/run.db") err = %v, want ErrMemoryDB`, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".claude", "runs")); !os.IsNotExist(err) {
			t.Fatalf("refused open created state under %s: %v", root, err)
		}
	})

	t.Run("busy timeout is set on the open", func(t *testing.T) {
		e := openTestEngine(t)
		var ms int
		if err := e.db.QueryRow(`PRAGMA busy_timeout`).Scan(&ms); err != nil {
			t.Fatalf("PRAGMA busy_timeout: %v", err)
		}
		if ms != BusyTimeoutMS {
			t.Fatalf("busy_timeout = %d, want %d", ms, BusyTimeoutMS)
		}
	})
}

// AC3: one idempotency key, one row. A replay finds it and repeats nothing.
func TestIdempotencyKeyUniqueness(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()

	first, err := NewEvent("CDT-643", KindSideEffect, Effect{
		Effect: "push",
		Intent: []byte(`{"sha":"abc"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	first.IdempotencyKey = "CDT-643:push:abc"
	seq, created, err := e.AppendIdempotent(ctx, first)
	if err != nil {
		t.Fatalf("first append: %v", err)
	}
	if !created {
		t.Fatal("first append reported created=false")
	}

	replay := first
	replay.Seq = 0
	seq2, created2, err := e.AppendIdempotent(ctx, replay)
	if err != nil {
		t.Fatalf("replay append must not error: %v", err)
	}
	if created2 {
		t.Fatal("replay append created a second row for the same key")
	}
	if seq2 != seq {
		t.Fatalf("replay returned seq %d, want the original %d", seq2, seq)
	}

	// A direct insert on the same key is a hard integrity failure. Raw, so the
	// partial unique index answers it and not the Go guard (which refuses any
	// INSERT into events outside Append).
	_, err = e.db.ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind, payload_json, idempotency_key)
		 VALUES ('2026-11-16T00:00:00Z', 'CDT-643', 'heartbeat', '{}', ?)`,
		first.IdempotencyKey)
	if err == nil {
		t.Fatal("duplicate idempotency_key insert succeeded")
	}
	if !isUniqueIndex(err) {
		t.Fatalf("duplicate insert err = %v, want a UNIQUE constraint failure", err)
	}
	if _, err := e.ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind, payload_json, idempotency_key)
		 VALUES ('2026-11-16T00:00:00Z', 'CDT-643', 'heartbeat', '{}', ?)`,
		first.IdempotencyKey); !errors.Is(err, ErrAppendOnly) {
		t.Fatalf("guarded insert err = %v, want ErrAppendOnly", err)
	}

	// NULL keys do not collide: most events carry no external effect.
	for i := 0; i < 3; i++ {
		appendEvent(t, e, "CDT-643", KindHeartbeat, HeartbeatPayload{Owner: "a", Token: 1})
	}
}

// AC2 + AC3 in code: Append is the only write path, at every layer.
func TestAppendOnlyEnforcement(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	appendEvent(t, e, "CDT-643", KindRunClaimed, ClaimPayload{Owner: "a", Token: 1})

	// Layer 2: the Go guard refuses the statement before SQLite sees it.
	for _, q := range []string{
		`UPDATE events SET kind = 'heartbeat' WHERE seq = 1`,
		`update main.events set payload_json = '{}'`,
		`DELETE FROM events WHERE run_id = 'CDT-643'`,
		`DELETE FROM main.events`,
		`WITH d AS (DELETE FROM events RETURNING seq) SELECT * FROM d`,
		`TRUNCATE TABLE events`,
		`REPLACE INTO events (seq, ts, run_id, kind) VALUES (1, 'x', 'y', 'z')`,
		`DROP TABLE events`,
		`ALTER TABLE events ADD COLUMN extra TEXT`,
		// Quoting is resolved before matching: a quoted identifier is the plain
		// name, so it cannot hide a write target from layer 2.
		`DROP TABLE "events"`,
		"DROP TABLE `events`",
		`ALTER TABLE "events" RENAME TO x`,
		`DELETE FROM "events"`,
		`DELETE FROM "main"."events" WHERE seq = 1`,
		`UPDATE "events" SET kind = 'heartbeat' WHERE seq = 1`,
		// Structure is append-only too: DROP/ALTER are refused on any table.
		`DROP TABLE lease`,
		`ALTER TABLE lease DROP COLUMN stall_limit_s`,
		`DROP INDEX idx_events_idem`,
		`INSERT INTO events (ts, run_id, kind) VALUES ('2026-11-16T00:00:00Z', 'r', 'heartbeat')`,
		`CREATE TRIGGER evil AFTER INSERT ON events BEGIN DELETE FROM events; END`,
	} {
		if _, err := e.ExecContext(ctx, q); !errors.Is(err, ErrAppendOnly) {
			t.Errorf("ExecContext(%q) err = %v, want ErrAppendOnly", q, err)
		}
		if _, err := e.QueryContext(ctx, q); !errors.Is(err, ErrAppendOnly) {
			t.Errorf("QueryContext(%q) err = %v, want ErrAppendOnly", q, err)
		}
		if _, err := e.QueryRow(ctx, q); !errors.Is(err, ErrAppendOnly) {
			t.Errorf("QueryRow(%q) err = %v, want ErrAppendOnly", q, err)
		}
	}

	// A read that only mentions events in a value is not a write.
	benign, err := e.QueryContext(ctx,
		`SELECT ? WHERE ? = 'update events set x = 1'`, "ok", "update events set x = 1")
	if err != nil {
		t.Errorf("guard refused a benign query: %v", err)
	} else {
		benign.Close() // the pool is one connection wide; an open read blocks the journal
	}

	// A quoted identifier in a read is the plain column, not a write target:
	// unquoting must not turn every quoted token into a refusal.
	ident, err := e.QueryContext(ctx, `SELECT "seq" FROM events WHERE run_id = ?`, "CDT-643")
	if err != nil {
		t.Errorf("guard refused a quoted-identifier read: %v", err)
	} else {
		ident.Close()
	}

	// Layer 3: the triggers, reached by bypassing the guard entirely.
	for _, q := range []string{
		`UPDATE events SET kind = 'heartbeat' WHERE seq = 1`,
		`DELETE FROM events WHERE seq = 1`,
	} {
		if _, err := e.db.ExecContext(ctx, q); err == nil {
			t.Errorf("raw %s succeeded: the append-only trigger is missing", q)
		} else if !strings.Contains(err.Error(), "append-only") {
			t.Errorf("raw %s err = %v, want the append-only trigger message", q, err)
		}
	}

	// The journal is unchanged: one row, the claim.
	rows, err := e.Events(ctx, "CDT-643")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Kind != KindRunClaimed {
		t.Fatalf("journal after mutation attempts = %+v, want the single claim row", rows)
	}

	// Layer 1: the package surface has no mutation call. The engine exposes
	// Append, AppendIdempotent, and AppendChecked, and nothing that updates a
	// row. This assertion fails the build if that set changes shape.
	// SPEC-047 M5 adds exactly one read-side method, EventsAfter. SPEC-055 AC4
	// adds SetReadHook, a read-count observer that mutates no row. SPEC-062 AC4
	// adds SetCommitHook (the write-through observer a derived read model folds
	// forward) and ResetStateCache (the whole-cache reset a regressed journal
	// takes); both mutate no row — the append-only rule is unchanged. Every
	// other name here is unchanged.
	want := []string{
		"AllEvents", "Append", "AppendChecked", "AppendIdempotent", "Close", "Events",
		"EventsAfter", "ExecContext", "Path", "QueryContext", "QueryRow",
		"ResetStateCache", "RunState", "SetCommitHook", "SetReadHook", "Transact",
	}
	if got := exportedMethods(&Engine{}); !reflect.DeepEqual(got, want) {
		t.Errorf("Engine methods = %v, want %v", got, want)
	}
}

// exportedMethods lists the exported methods of v, sorted, for the surface test.
func exportedMethods(v any) []string {
	typ := reflect.TypeOf(v)
	out := make([]string, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		m := typ.Method(i)
		if m.IsExported() {
			out = append(out, m.Name)
		}
	}
	return out
}

// SPEC-047 M5 + AC9: EventsAfter is the read-side cursor the live streams
// resume from. It returns every row after a seq, in seq order, and it cannot
// write.
func TestEventsAfterReadsAndCannotWrite(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()

	// Rows across two runs: the cursor is global to the journal, not per run.
	appendEvent(t, e, "CDT-643", KindRunClaimed, ClaimPayload{Owner: "a", Token: 1})
	appendEvent(t, e, "CDT-643", KindHeartbeat, HeartbeatPayload{Owner: "a", Token: 1})
	appendEvent(t, e, "CDT-716", KindRunClaimed, ClaimPayload{Owner: "b", Token: 2})
	appendEvent(t, e, "CDT-716", KindHeartbeat, HeartbeatPayload{Owner: "b", Token: 2})
	withCard, err := NewEvent("CDT-716", KindRunCompleted, CompletePayload{})
	if err != nil {
		t.Fatal(err)
	}
	withCard.Card = &CardRef{Path: ".claude/autopilot/CDT-716.jsonl", TS: "2026-11-16T00:00:00Z", RunID: "CDT-716"}
	if _, err := e.Append(ctx, withCard); err != nil {
		t.Fatalf("append with card reference: %v", err)
	}
	all, err := e.AllEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 {
		t.Fatalf("journal has %d rows, want 5", len(all))
	}
	maxSeq := all[len(all)-1].Seq

	t.Run("after <= 0 reads from the head", func(t *testing.T) {
		for _, after := range []int64{0, -1} {
			got, err := e.EventsAfter(ctx, after)
			if err != nil {
				t.Fatalf("EventsAfter(%d): %v", after, err)
			}
			if len(got) != len(all) {
				t.Fatalf("EventsAfter(%d) returned %d rows, want all %d", after, len(got), len(all))
			}
			for i := range got {
				if got[i].Seq != int64(i+1) {
					t.Fatalf("EventsAfter(%d) row %d has seq %d, want %d", after, i, got[i].Seq, i+1)
				}
				if i > 0 && got[i-1].Seq >= got[i].Seq {
					t.Fatalf("rows are not ascending in seq: %d then %d", got[i-1].Seq, got[i].Seq)
				}
				if got[i].Seq != all[i].Seq {
					t.Fatalf("EventsAfter(%d) row %d = seq %d, want %d", after, i, got[i].Seq, all[i].Seq)
				}
			}
		}
	})

	t.Run("a mid-cursor returns exactly the tail", func(t *testing.T) {
		got, err := e.EventsAfter(ctx, 2)
		if err != nil {
			t.Fatalf("EventsAfter(2): %v", err)
		}
		if len(got) != 3 {
			t.Fatalf("EventsAfter(2) returned %d rows, want the 3-row tail", len(got))
		}
		for i, ev := range got {
			if want := int64(i + 3); ev.Seq != want {
				t.Fatalf("tail row %d has seq %d, want %d", i, ev.Seq, want)
			}
			if ev.RunID != "CDT-716" {
				t.Errorf("tail row %d has run_id %q, want CDT-716", i, ev.RunID)
			}
			if ev.Kind != all[i+2].Kind {
				t.Errorf("tail row %d has kind %q, want %q", i, ev.Kind, all[i+2].Kind)
			}
			if string(ev.Payload) != string(all[i+2].Payload) {
				t.Errorf("tail row %d payload = %s, want %s", i, ev.Payload, all[i+2].Payload)
			}
		}
		want := *all[4].Card
		if got[2].Card == nil || *got[2].Card != want {
			t.Fatalf("tail row 2 card = %+v, want %+v", got[2].Card, want)
		}
	})

	t.Run("a cursor past the last seq is empty, not an error", func(t *testing.T) {
		for _, after := range []int64{maxSeq, maxSeq + 100} {
			got, err := e.EventsAfter(ctx, after)
			if err != nil {
				t.Fatalf("EventsAfter(%d) err = %v, want nil", after, err)
			}
			if len(got) != 0 {
				t.Fatalf("EventsAfter(%d) returned %d rows, want none", after, len(got))
			}
		}
	})

	t.Run("a cancelled context returns promptly", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		start := time.Now()
		_, err := e.EventsAfter(cctx, 0)
		if err == nil {
			t.Fatal("EventsAfter on a cancelled context returned nil error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled read err = %v, want context.Canceled", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("cancelled read returned after %v, want promptly", d)
		}
	})

	t.Run("a closed engine errors, it does not panic", func(t *testing.T) {
		closed := openTestEngine(t)
		appendEvent(t, closed, "CDT-716", KindRunClaimed, ClaimPayload{Owner: "c", Token: 1})
		if err := closed.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := closed.EventsAfter(context.Background(), 0); err == nil {
			t.Fatal("EventsAfter on a closed engine returned nil error")
		}
	})

	// AC9: the method carries rows out and nothing back in. It is a method on
	// *Engine only, so a stream gets data, never a queryer, a transaction, or
	// the pool, and cannot write through it.
	var read func(context.Context, int64) ([]Event, error) = e.EventsAfter
	_ = read
	engine, ok := reflect.TypeOf(&Engine{}).MethodByName("EventsAfter")
	if !ok {
		t.Fatal("*Engine has no EventsAfter")
	}
	if n := engine.Type.NumOut(); n != 2 {
		t.Fatalf("EventsAfter returns %d values, want 2 (rows, error)", n)
	}
	if got := engine.Type.Out(0).String(); got != "[]journal.Event" {
		t.Errorf("EventsAfter returns %s, want []journal.Event", got)
	}
	if _, ok := reflect.TypeOf(&Tx{}).MethodByName("EventsAfter"); ok {
		t.Error("Tx gained EventsAfter: a stream must never run inside a transaction")
	}
	if _, ok := reflect.TypeOf((*Doer)(nil)).Elem().MethodByName("EventsAfter"); ok {
		t.Error("Doer gained EventsAfter: the write surface stays frozen")
	}

	// Reading changed nothing in the journal.
	after, err := e.AllEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(all) {
		t.Fatalf("journal has %d rows after reads, want %d", len(after), len(all))
	}
}

// AC2: the row carries a card reference, never a card copy.
func TestCardReferenceOnly(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()

	ev, err := NewEvent("CDT-643", KindRunCompleted, CompletePayload{})
	if err != nil {
		t.Fatal(err)
	}
	ev.Card = &CardRef{
		Path:  ".claude/autopilot/CDT-643.jsonl",
		TS:    "2026-11-16T00:00:00Z",
		RunID: "CDT-643",
	}
	if _, err := e.Append(ctx, ev); err != nil {
		t.Fatalf("append with card reference: %v", err)
	}

	rows, err := e.Events(ctx, "CDT-643")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Card == nil {
		t.Fatalf("rows = %+v, want one row with a card reference", rows)
	}
	if *rows[0].Card != *ev.Card {
		t.Fatalf("card reference = %+v, want %+v", *rows[0].Card, *ev.Card)
	}

	// The schema carries exactly the three reference columns and no more.
	cols, err := columnNames(e.db, "events")
	if err != nil {
		t.Fatal(err)
	}
	var cardCols []string
	for _, c := range cols {
		if strings.HasPrefix(c, "card_") {
			cardCols = append(cardCols, c)
		}
	}
	if !reflect.DeepEqual(cardCols, cardColumns[:]) {
		t.Fatalf("card columns = %v, want %v", cardCols, cardColumns[:])
	}

	// A reference missing any part is refused.
	bad := ev
	bad.Card = &CardRef{Path: "p"}
	if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("partial card reference err = %v, want ErrInvalid", err)
	}

	// The journal writes no card: it has no card writer at all.
	if _, err := os.Stat(filepath.Join(filepath.Dir(e.Path()), "card.jsonl")); err == nil {
		t.Fatal("a card file appeared in the journal directory")
	}
}

func columnNames(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SPEC-062 AC4 (round 2): the per-run replay cache folds a committed batch
// forward only when the batch's rows continue the cached state. A run that grew
// rows from another writer in between leaves a silently incomplete state that
// RunMaxSeq still validates as current, so the run drops and its next read folds
// the whole journal. Rows the same writer commits in order keep the cache — the
// cheap serve AC4 exists for is untouched.
func TestCDT892CacheCommitDropsAGappedRunState(t *testing.T) {
	eng := openTestEngine(t)
	ctx := context.Background()
	runID := "CDT-892-gap"
	appendEvent(t, eng, runID, KindRunClaimed, ClaimPayload{Owner: "node-agent-1", Token: 1,
		Ticket: runID, Workflow: "ticket", Model: "sonnet"})
	appendEvent(t, eng, runID, KindRunStarted, StartPayload{StallLimitS: 270})

	// The per-run cache rolls forward only for a process that observes commits:
	// chiefd installs its read model there; the proof installs the no-op observer
	// and watches the cache directly.
	eng.SetCommitHook(func([]Event) {})

	cached, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if cached.LastSeq != 2 {
		t.Fatalf("the cached replay ends at seq %d, want 2", cached.LastSeq)
	}

	// A second writer on the same journal file appends rows the first writer's
	// cache never sees: the shared-record shape the node agent and chiefd run.
	other, err := OpenPath(ctx, eng.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	for i := 0; i < 2; i++ {
		appendEvent(t, other, runID, KindHeartbeat, HeartbeatPayload{Owner: "node-agent-1", Token: 1})
	}

	// The first writer commits a row of its own at seq 5, past the gap at 3–4.
	appendEvent(t, eng, runID, KindRunProgress, ProgressPayload{LastOutputTS: NowUTC()})

	eng.stateMu.Lock()
	_, held := eng.states[runID]
	eng.stateMu.Unlock()
	if held {
		t.Error("the cache kept the run's state across a seq gap: the fold is silently " +
			"incomplete and RunMaxSeq validates it as current, so the serve is wrong")
	}

	got, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Replay(rows)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunState after the gap = %+v, want the full fold %+v", got, want)
	}
	if got.LastSeq != 5 || got.EventCount != 5 {
		t.Errorf("RunState after the gap: LastSeq %d over %d events, want 5 over 5: the "+
			"foreign rows must be in the answer", got.LastSeq, got.EventCount)
	}

	// The control: an in-order commit by the same writer keeps the cache and
	// rolls it forward.
	appendEvent(t, eng, runID, KindRunProgress, ProgressPayload{LastOutputTS: NowUTC()})
	eng.stateMu.Lock()
	rolled, held := eng.states[runID]
	eng.stateMu.Unlock()
	if !held {
		t.Fatal("an in-order commit dropped the cached state: AC4's warm serve folds no row")
	}
	if rolled.LastSeq != 6 {
		t.Errorf("the rolled-forward state ends at seq %d, want 6", rolled.LastSeq)
	}
}
