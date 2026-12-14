package journal

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// legacySchemaSQL is the pre-CDT-671 DDL — the shape the live
// .claude/runs/run.db carries (SPEC-044 CDT-824): the events CHECK admits the
// eleven kinds and refuses run_progress, and journal_meta stamps version 1.
func legacySchemaSQL(t *testing.T) string {
	t.Helper()
	// The fixture is the shipped file, not a retyped copy of it: a retyped copy
	// drifts from the store the migration has to raise.
	b, err := os.ReadFile(filepath.Join("testdata", "legacy-pre-cdt-671.sql"))
	if err != nil {
		t.Fatalf("read the legacy schema fixture: %v", err)
	}
	return string(b)
}

// rawOpen opens a store with the driver alone — no journal engine, so nothing
// migrates and nothing guards: the shape a store built by an older build has
// before this build ever reaches it.
func rawOpen(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsnFor(path))
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// legacyRow is one seeded event: the columns the migration must carry across.
type legacyRow struct {
	ts, runID, kind, payload, key string
	card                          *CardRef
}

// legacyRows is the seed of the fixture store: every kind the pre-CDT-671 CHECK
// admits, over three runs, with an idempotency key and a card reference.
func legacyRows() []legacyRow {
	const ts = "2026-11-19T12:00:00Z"
	card := &CardRef{Path: ".claude/cards/CDT-643.md", TS: ts, RunID: "CDT-643"}
	return []legacyRow{
		{ts, "CDT-643", "run_claimed", `{"owner":"node-agent-1","token":1}`, "", nil},
		{ts, "CDT-643", "lease_acquired", `{"owner":"node-agent-1","token":2}`, "", nil},
		{ts, "CDT-643", "run_started", `{"workflow":"orchestrate"}`, "agent.start:CDT-643#1", nil},
		{ts, "CDT-643", "stint_started", `{"stint":"ic5"}`, "", nil},
		{ts, "CDT-643", "heartbeat", `{"beat":1}`, "", card},
		{ts, "CDT-643", "side_effect", `{"effect":"git.push","intent":{"sha":"abc"}}`,
			"push:abc", nil},
		{ts, "CDT-671", "run_halted", `{"reason":"stalled"}`, "", nil},
		{ts, "CDT-671", "run_resumed", `{"budget":1}`, "", nil},
		{ts, "CDT-816", "repair", `{"repaired":true}`, "", nil},
		{ts, "CDT-816", "run_completed", `{}`, "", nil},
		{ts, "CDT-816", "run_failed", `{"exit":2}`, "", nil},
	}
}

// buildLegacyStore writes a store shaped like the live one and seeds it. It
// returns the path and the rows it holds, in seq order.
func buildLegacyStore(t *testing.T) (string, []Event) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run.db")
	db := rawOpen(t, path)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, legacySchemaSQL(t)); err != nil {
		t.Fatalf("apply the legacy schema: %v", err)
	}
	// The store refuses the kind this build writes: that is the drift, asserted
	// before anything migrates it.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind) VALUES ('2026-11-19T12:00:00Z', 'x', 'run_progress')`); err == nil {
		t.Fatal("the fixture store accepts run_progress — it is not the drifted shape")
	}
	var want []Event
	var seq int64
	for _, r := range legacyRows() {
		seq++
		var cardPath, cardTS, cardRun any
		if r.card != nil {
			cardPath, cardTS, cardRun = r.card.Path, r.card.TS, r.card.RunID
		}
		var key any
		if r.key != "" {
			key = r.key
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO events (ts, run_id, kind, payload_json, idempotency_key,
			                    card_path, card_ts, card_run_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ts, r.runID, r.kind, r.payload, key, cardPath, cardTS, cardRun); err != nil {
			t.Fatalf("seed %s/%s: %v", r.runID, r.kind, err)
		}
		want = append(want, Event{Seq: seq, TS: r.ts, RunID: r.runID,
			Kind: Kind(r.kind), Payload: []byte(r.payload), IdempotencyKey: r.key,
			Card: r.card})
	}
	return path, want
}

// metaValue reads one journal_meta row over the driver alone.
func metaValue(t *testing.T, path, key string) string {
	t.Helper()
	db := rawOpen(t, path)
	var v string
	if err := db.QueryRowContext(context.Background(),
		`SELECT value FROM journal_meta WHERE key = ?`, key).Scan(&v); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("read %s: %v", key, err)
	}
	return v
}

// schemaNames lists the stored names of one sqlite_master type that match a LIKE
// pattern, in name order. The implicit index SQLite builds for a TEXT PRIMARY KEY
// is outside the patterns the tests name: it is not the journal's named surface.
func schemaNames(t *testing.T, path, typ, like string) []string {
	t.Helper()
	db := rawOpen(t, path)
	rows, err := db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = ? AND name LIKE ? ORDER BY name`, typ, like)
	if err != nil {
		t.Fatalf("read %s names: %v", typ, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func eventsTableDDL(t *testing.T, path string) string {
	t.Helper()
	db := rawOpen(t, path)
	var ddl string
	if err := db.QueryRowContext(context.Background(),
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'events'`).
		Scan(&ddl); err != nil {
		t.Fatalf("read the events DDL: %v", err)
	}
	return ddl
}

// AC2: a store shaped like the live one migrates at open with no data loss, and
// the progress kind this build writes lands on it afterwards.
func TestLegacyStoreMigratesAtOpen(t *testing.T) {
	path, seeded := buildLegacyStore(t)
	ctx := context.Background()

	e, err := OpenPath(ctx, path)
	if err != nil {
		t.Fatalf("OpenPath on the drifted store: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })

	// Every row survives with every column, in seq order.
	got, err := e.AllEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, seeded) {
		t.Errorf("rows after the migration = %+v, want %+v", got, seeded)
	}

	// journal_meta records the migrated version.
	if v := metaValue(t, path, "schema_version"); v != SchemaVersion {
		t.Errorf("schema_version = %q, want %q", v, SchemaVersion)
	}

	// The rebuilt CHECK admits every kind, and the triggers and indexes come back
	// under their canonical names.
	ddl := eventsTableDDL(t, path)
	for _, k := range AllKinds {
		if !strings.Contains(ddl, "'"+string(k)+"'") {
			t.Errorf("the migrated CHECK omits %q", k)
		}
	}
	wantIdx := []string{"idx_events_idem", "idx_events_run_kind", "idx_events_run_seq"}
	if got := schemaNames(t, path, "index", "idx_%"); !reflect.DeepEqual(got, wantIdx) {
		t.Errorf("indexes = %v, want %v", got, wantIdx)
	}
	wantTrg := []string{"events_no_delete", "events_no_update"}
	if got := schemaNames(t, path, "trigger", "events_%"); !reflect.DeepEqual(got, wantTrg) {
		t.Errorf("triggers = %v, want %v", got, wantTrg)
	}
	// The rebuild left nothing behind.
	for _, n := range append(schemaNames(t, path, "table", "%"),
		schemaNames(t, path, "index", "%")...) {
		if strings.HasPrefix(n, migratedEventsTable) {
			t.Errorf("the rebuild left %q in the store", n)
		}
	}
	// Layer 3 is live on the rebuilt table: the trigger, not the Go guard, refuses
	// the UPDATE (reached on the driver, so layers 1 and 2 are out of the way).
	if _, err := rawOpen(t, path).ExecContext(ctx,
		`UPDATE events SET run_id = 'x' WHERE seq = 1`); err == nil {
		t.Error("events_no_update did not refuse an UPDATE on the rebuilt table")
	}
	// The partial unique index is live: the seeded key refuses a second row.
	if _, err := rawOpen(t, path).ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind, idempotency_key)
		 VALUES ('2026-11-19T12:00:00Z', 'CDT-643', 'heartbeat', 'push:abc')`); err == nil {
		t.Error("idx_events_idem did not refuse a replayed idempotency key")
	}

	// AC1 on the migrated store: the progress row lands, at a seq past every
	// seq the store ever handed out.
	last := seeded[len(seeded)-1].Seq
	ev, err := NewEvent("CDT-643", KindRunProgress,
		ProgressPayload{LastOutputTS: "2026-11-19T12:05:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	seq, err := e.Append(ctx, ev)
	if err != nil {
		t.Fatalf("the migrated store refused run_progress: %v", err)
	}
	if seq <= last {
		t.Errorf("progress seq = %d, want more than the migrated max %d — seq is "+
			"never reused", seq, last)
	}
	next, err := e.Append(ctx, mustEvent(t, "CDT-643", KindHeartbeat, nil))
	if err != nil {
		t.Fatal(err)
	}
	if next <= seq {
		t.Errorf("seq moved %d -> %d: the migrated store is not monotonic", seq, next)
	}

	// A reopen of the migrated store stamps nothing and rebuilds nothing.
	before := eventsTableDDL(t, path)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e2, err := OpenPath(ctx, path)
	if err != nil {
		t.Fatalf("reopen the migrated store: %v", err)
	}
	defer e2.Close() //nolint:errcheck
	if got := eventsTableDDL(t, path); got != before {
		t.Error("the reopen rebuilt the events table a second time")
	}
	if v := metaValue(t, path, "schema_version"); v != SchemaVersion {
		t.Errorf("schema_version after reopen = %q, want %q", v, SchemaVersion)
	}
	rows, err := e2.AllEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(seeded)+2 {
		t.Errorf("rows after reopen = %d, want %d", len(rows), len(seeded)+2)
	}
}

// AC2: a store the current schema already admits is stamped, not rebuilt. The
// canary index rides the store into the open: a rebuild drops the table, and
// with it every index that is not rebuilt under a canonical name.
func TestMigrateStampsAStoreThatAlreadyAdmitsTheKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.db")
	ctx := context.Background()
	db := rawOpen(t, path)
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		t.Fatalf("apply the current schema: %v", err)
	}
	// A version-1 store whose CHECK already carries run_progress: the shape the
	// CDT-671 build created.
	if _, err := db.ExecContext(ctx,
		`UPDATE journal_meta SET value = '1' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`CREATE INDEX canary_events_ts ON events(ts)`); err != nil {
		t.Fatal(err)
	}

	e, err := OpenPath(ctx, path)
	if err != nil {
		t.Fatalf("OpenPath on a store the schema admits: %v", err)
	}
	defer e.Close() //nolint:errcheck

	if v := metaValue(t, path, "schema_version"); v != SchemaVersion {
		t.Errorf("schema_version = %q, want the stamp %q", v, SchemaVersion)
	}
	var found int
	if err := rawOpen(t, path).QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'canary_events_ts'`).
		Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Error("the canary index is gone — the store was rebuilt, not stamped")
	}
}

// AC2: a store newer than this build refuses the open through ErrSchemaVersion,
// and an unreadable stamp refuses too. Nothing degrades silently, and the store
// is left exactly as it was.
func TestMigrateRefusesANewerStore(t *testing.T) {
	for _, stamp := range []string{"3", "2027.1", ""} {
		t.Run("stamp "+stamp, func(t *testing.T) {
			path, seeded := buildLegacyStore(t)
			ctx := context.Background()
			if _, err := rawOpen(t, path).ExecContext(ctx,
				`UPDATE journal_meta SET value = ? WHERE key = 'schema_version'`, stamp); err != nil {
				t.Fatal(err)
			}
			before := eventsTableDDL(t, path)

			e, err := OpenPath(ctx, path)
			if err == nil {
				_ = e.Close()
				t.Fatalf("OpenPath accepted a store stamped %q", stamp)
			}
			if !errors.Is(err, ErrSchemaVersion) {
				t.Errorf("err = %v, want %v", err, ErrSchemaVersion)
			}
			if v := metaValue(t, path, "schema_version"); v != stamp {
				t.Errorf("the refused store was rewritten: schema_version = %q, want %q", v, stamp)
			}
			if got := eventsTableDDL(t, path); got != before {
				t.Error("the refused store had its events table changed")
			}
			// The rows the store held are the rows it still holds.
			db := rawOpen(t, path)
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM events`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != len(seeded) {
				t.Errorf("rows = %d, want %d", n, len(seeded))
			}
		})
	}
}

// AC2: a rebuild that fails refuses the open loudly and leaves the old store
// standing — the same shape a crash mid-migration has. The blocker is a table on
// the name the rebuild writes into, so the copy fails after the store is open.
func TestMigrationFailureRefusesTheOpen(t *testing.T) {
	path, seeded := buildLegacyStore(t)
	ctx := context.Background()
	db := rawOpen(t, path)
	if _, err := db.ExecContext(ctx,
		`CREATE TABLE events_new (x)`); err != nil {
		t.Fatal(err)
	}
	before := eventsTableDDL(t, path)

	e, err := OpenPath(ctx, path)
	if err == nil {
		_ = e.Close()
		t.Fatal("OpenPath served a half-migrated store")
	}
	if !errors.Is(err, ErrSchemaVersion) {
		t.Errorf("err = %v, want %v", err, ErrSchemaVersion)
	}
	if v := metaValue(t, path, "schema_version"); v != "1" {
		t.Errorf("schema_version = %q, want the store to stay at 1", v)
	}
	if got := eventsTableDDL(t, path); got != before {
		t.Error("the failed migration changed the stored events table")
	}
	if _, err := rawOpen(t, path).ExecContext(ctx,
		`INSERT INTO events (ts, run_id, kind) VALUES ('2026-11-19T12:00:00Z', 'x', 'run_progress')`); err == nil {
		t.Error("the old CHECK is gone — the store is half-migrated")
	}

	// Clear the blocker and the same store migrates, with its rows.
	if _, err := rawOpen(t, path).ExecContext(ctx, `DROP TABLE events_new`); err != nil {
		t.Fatal(err)
	}
	e2, err := OpenPath(ctx, path)
	if err != nil {
		t.Fatalf("OpenPath after the blocker cleared: %v", err)
	}
	defer e2.Close() //nolint:errcheck
	rows, err := e2.AllEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows, seeded) {
		t.Errorf("rows after the retry = %+v, want %+v", rows, seeded)
	}
	if v := metaValue(t, path, "schema_version"); v != SchemaVersion {
		t.Errorf("schema_version = %q, want %q", v, SchemaVersion)
	}
}

// AC1: a journal the current embedded schema.sql creates accepts and stores
// every kind in the closed set, run_progress included.
func TestCurrentSchemaAdmitsEveryKind(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	for _, k := range AllKinds {
		ev := mustEvent(t, "CDT-824", k, nil)
		if k == KindSideEffect {
			// The row contract of this kind: an intent row names its effect and
			// carries a key (Event.Validate, not the CHECK).
			ev = mustEvent(t, "CDT-824", k, Effect{Effect: "git.push",
				Intent: json.RawMessage(`{"sha":"abc"}`)})
			ev.IdempotencyKey = "git.push:abc"
		}
		if _, err := e.Append(ctx, ev); err != nil {
			t.Errorf("the store this build creates refused %q: %v", k, err)
		}
	}
	if v := metaValue(t, e.Path(), "schema_version"); v != SchemaVersion {
		t.Errorf("a fresh store stamps schema_version = %q, want %q", v, SchemaVersion)
	}
}

// The rebuild statements are cut from the embedded schema, so the migration
// cannot ship a shape schema.sql does not.
func TestRebuildStatementsComeFromSchemaSQL(t *testing.T) {
	if !strings.Contains(rebuildTable, "CREATE TABLE IF NOT EXISTS "+migratedEventsTable) {
		t.Errorf("rebuildTable = %.80s, want the events shape under the temporary name",
			rebuildTable)
	}
	if strings.Contains(rebuildTable, "CREATE TABLE IF NOT EXISTS events (") {
		t.Error("rebuildTable creates events — the swap would collide with the stored table")
	}
	for _, k := range AllKinds {
		if !strings.Contains(rebuildTable, "'"+string(k)+"'") {
			t.Errorf("rebuildTable omits %q — schema.sql and the migration have drifted", k)
		}
	}
	if n := strings.Count(rebuildCopy, eventColumns); n != 2 {
		t.Errorf("rebuildCopy = %s, want every column named twice", rebuildCopy)
	}
	if strings.Contains(rebuildCopy, "?") {
		t.Error("rebuildCopy binds a value: the copy is a constant statement")
	}
}
