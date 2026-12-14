package journal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// migrationFloorSchemaVersion is the lowest stamp this build can raise. A store
// stamped below it, or stamped with text this build cannot read, refuses the
// open — never a silent degrade (SPEC-044 CDT-824 AC2).
const migrationFloorSchemaVersion = 1

// migratedEventsTable is the temporary name the rebuild writes into before it
// swaps places with the stored events table.
const migratedEventsTable = "events_new"

// The events DDL is cut out of the embedded schema.sql, not restated here. One
// DDL home is the contract (schema.go), so a schema change reaches a migrated
// store the same way it reaches a new one. The table statement runs to the first
// line-initial `);`; the index and trigger statements carry no inner semicolon
// before their own end.
var (
	eventsCreateRE  = regexp.MustCompile(`(?is)CREATE TABLE IF NOT EXISTS events\b[\s\S]*?\n\);`)
	eventsIndexRE   = regexp.MustCompile(`(?is)CREATE (?:UNIQUE )?INDEX IF NOT EXISTS idx_events_\w+[^;]*;`)
	eventsTriggerRE = regexp.MustCompile(`(?is)CREATE TRIGGER IF NOT EXISTS events_no_\w+[\s\S]*?\nEND;`)
)

// eventColumns is the whole row, in the order the rebuild copies it. seq is
// copied, not regenerated: a migrated store keeps every seq it ever handed out.
const eventColumns = "seq, ts, run_id, kind, payload_json, idempotency_key, " +
	"card_path, card_ts, card_run_id"

// stampSchemaVersionSQL records the version a store now carries. The value is a
// build constant, bound, never interpolated.
const stampSchemaVersionSQL = `INSERT INTO journal_meta (key, value) VALUES ('schema_version', ?)
   ON CONFLICT(key) DO UPDATE SET value = excluded.value`

// The rebuild statements, cut from schemaSQL once, at package init.
var (
	rebuildTable    string
	rebuildCopy     string
	rebuildIndexes  []string
	rebuildTriggers []string
	// schemaVersionNumber is SchemaVersion as an integer, for the "the store is
	// newer than this build" test. A non-integer SchemaVersion is a source
	// defect, not a runtime state.
	schemaVersionNumber int
)

func init() {
	create := eventsCreateRE.FindString(schemaSQL)
	if create == "" {
		panic("journal: schema.sql carries no events CREATE TABLE statement")
	}
	rebuildTable = strings.Replace(create, "CREATE TABLE IF NOT EXISTS events",
		"CREATE TABLE IF NOT EXISTS "+migratedEventsTable, 1)
	rebuildCopy = fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM events",
		migratedEventsTable, eventColumns, eventColumns)
	rebuildIndexes = eventsIndexRE.FindAllString(schemaSQL, -1)
	rebuildTriggers = eventsTriggerRE.FindAllString(schemaSQL, -1)
	if n := len(rebuildIndexes); n != 3 {
		panic(fmt.Sprintf("journal: schema.sql carries %d events indexes, want 3", n))
	}
	if n := len(rebuildTriggers); n != 2 {
		panic(fmt.Sprintf("journal: schema.sql carries %d events triggers, want 2", n))
	}
	n, err := parseSchemaVersion(SchemaVersion)
	if err != nil {
		panic("journal: SchemaVersion is not an integer: " + err.Error())
	}
	schemaVersionNumber = n
}

// parseSchemaVersion reads one journal_meta('schema_version') stamp.
func parseSchemaVersion(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("%w: %q is not an integer", ErrSchemaVersion, s)
	}
	return n, nil
}

// migrateSchemaVersion raises a store stamped below SchemaVersion to this
// build's schema and stamps the new version in the same breath.
//
// It rides the trusted-DDL channel — *sql.DB and a pooled *sql.Conn direct, the
// same channel init applies schema.sql through. execGuard, layer 2 of the
// append-only rule, refuses every DROP and ALTER, and it must keep doing that
// for every other caller: this migration is the one deliberate, audited
// exception, and its audit trail is journal_meta('schema_version'). The stamp
// lands in the same transaction as the shape change, so a store is at the old
// version with the old shape or at the new one with the new shape, never in
// between, and a failure refuses the open loudly (SPEC-044 CDT-824 AC2).
func (e *Engine) migrateSchemaVersion(ctx context.Context, from string) error {
	n, err := parseSchemaVersion(from)
	if err != nil {
		return err
	}
	if n < migrationFloorSchemaVersion {
		return fmt.Errorf("%w: journal is %s, this build migrates from %d up",
			ErrSchemaVersion, from, migrationFloorSchemaVersion)
	}
	ddl, err := e.eventsDDL(ctx)
	if err != nil {
		return err
	}
	// Drift is detected from the stored DDL, never from the stamp alone: a store
	// the current shape already admits is stamped, not rebuilt.
	if ddlAdmitsAllKinds(ddl) {
		if _, err := e.db.ExecContext(ctx, stampSchemaVersionSQL, SchemaVersion); err != nil {
			return fmt.Errorf("journal: stamp schema_version %s: %w", SchemaVersion, wrapBusy(err))
		}
		return nil
	}
	if err := e.rebuildEvents(ctx); err != nil {
		return fmt.Errorf("%w: journal is %s and refuses the rebuild: %v",
			ErrSchemaVersion, from, err)
	}
	return nil
}

// rebuildEvents raises a drifted store inside one transaction: it rebuilds the
// events table from the embedded shape when the stored shape still refuses a
// kind this build writes, then stamps the version. Every row keeps its seq and
// every column, and the indexes and triggers come back under their canonical
// names.
//
// The transaction is driven on one pooled connection the way Engine.Transact
// drives it — BEGIN IMMEDIATE on the connection, COMMIT at the end — because the
// pool is one connection wide: a write transaction and its reads are that
// connection, and a second writer waits on the busy timeout. The drift reading
// is taken again under that lock, because a second open may have raised this
// store while this one waited.
func (e *Engine) rebuildEvents(ctx context.Context) error {
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("take the write connection: %w", wrapBusy(err))
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin: %w", wrapBusy(err))
	}
	committed := false
	defer func() {
		if !committed {
			// Best effort: a failed statement already left a dead transaction and
			// closing the connection drops it. The old table stands.
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	stored, err := eventsDDLFrom(ctx, conn)
	if err != nil {
		return err
	}
	if !ddlAdmitsAllKinds(stored) {
		if err := swapEventsTable(ctx, conn); err != nil {
			return err
		}
	}
	// The stamp is the last write, in the same transaction as the shape change:
	// the version and the shape commit together.
	if _, err := conn.ExecContext(ctx, stampSchemaVersionSQL, SchemaVersion); err != nil {
		return fmt.Errorf("stamp schema_version: %w", wrapBusy(err))
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit: %w", wrapBusy(err))
	}
	committed = true
	return nil
}

// swapEventsTable builds the current shape beside the stored table, moves every
// row across with its seq, and swaps the two. A count that does not match fails
// the transaction: no seq was ever handed out from the new table, so a mismatch
// is a lost row, and the open is refused rather than served.
func swapEventsTable(ctx context.Context, conn *sql.Conn) error {
	var before int64
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM events`).Scan(&before); err != nil {
		return fmt.Errorf("count rows: %w", wrapBusy(err))
	}
	for _, stmt := range []string{rebuildTable, rebuildCopy} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("build %s: %w", migratedEventsTable, wrapBusy(err))
		}
	}
	var after int64
	if err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM `+migratedEventsTable).Scan(&after); err != nil {
		return fmt.Errorf("count copied rows: %w", wrapBusy(err))
	}
	if after != before {
		return fmt.Errorf("copied %d of %d rows", after, before)
	}
	// DROP takes the stored table's indexes and triggers with it, so the canonical
	// ones are created against the renamed table.
	stmts := []string{
		`DROP TABLE events`,
		`ALTER TABLE ` + migratedEventsTable + ` RENAME TO events`,
	}
	stmts = append(stmts, rebuildIndexes...)
	stmts = append(stmts, rebuildTriggers...)
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply %.60s: %w",
				strings.Join(strings.Fields(stmt), " "), wrapBusy(err))
		}
	}
	return nil
}

// rowQueryer is the single-row read surface of the pool, a connection, and a
// transaction, so one DDL reading serves the pre-check and the locked reading.
type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// eventsDDL reads back the shape the store actually carries. sqlite_master is
// the only place a live store writes its own DDL down, so it is the only honest
// drift reading.
func (e *Engine) eventsDDL(ctx context.Context) (string, error) {
	return eventsDDLFrom(ctx, e.db)
}

func eventsDDLFrom(ctx context.Context, q rowQueryer) (string, error) {
	var ddl string
	row := q.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'events'`)
	switch err := row.Scan(&ddl); {
	case err == nil:
		return ddl, nil
	case errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("%w: the store carries no events table", ErrSchemaVersion)
	default:
		return "", fmt.Errorf("journal: read events DDL: %w", wrapBusy(err))
	}
}

// ddlAdmitsAllKinds reports whether stored events DDL admits every kind this
// build writes. schema.sql's CHECK list and AllKinds are pinned to each other by
// TestKindSetMatchesSchema, so the text reading is the closed set.
func ddlAdmitsAllKinds(ddl string) bool {
	for _, k := range AllKinds {
		if !strings.Contains(ddl, "'"+string(k)+"'") {
			return false
		}
	}
	return true
}
