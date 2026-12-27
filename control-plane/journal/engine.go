package journal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// Engine is an open journal: one file, one writer at a time.
type Engine struct {
	db   *sql.DB
	path string

	// readMu guards readHook, the read-count seam (SPEC-055 AC4). A hook is
	// installed by a test that counts decoded rows; production reads take the
	// nil path and pay nothing.
	readMu   sync.Mutex
	readHook ReadHook

	// commitMu guards commitHook, the commit write hook (SPEC-062 AC4): the
	// observer of the rows one committed transaction appended. Production
	// chiefd installs the read model's update; a test counts the calls.
	commitMu   sync.Mutex
	commitHook CommitHook

	// stateMu guards states, the per-run cached replays SPEC-062 AC4 names:
	// one *State per run, each validated against the run's newest seq before
	// it answers, so an unchanged run is served from memory and decodes no
	// row. A stored state is immutable — the fold that replaces it stores a
	// fresh clone — so a reader that copied the pointer reads a consistent
	// snapshot.
	stateMu sync.Mutex
	states  map[string]*State
}

// stateCacheBound bounds the per-run replay cache. The journal carries one
// entry per run id a process has read; a process that has read more runs than
// this is long past the point a whole-cache reset costs less than the memory,
// and a reset only costs the next read its fold.
const stateCacheBound = 8192

// CommitHook observes the rows one committed transaction appended (SPEC-062
// AC4): the write-through seam a derived read model folds forward. It fires
// after the COMMIT and after the write connection is back in the pool, so
// every row it names is readable; a transaction that rolled back fires
// nothing. Idempotency replays (a key that was already recorded) wrote no row
// and are not in the batch.
//
// The hook runs on the writing goroutine, must be fast, and must not call back
// into the Engine.
type CommitHook func([]Event)

// SetCommitHook installs the commit write hook; a nil hook clears it. The
// engine keeps one hook — the read model is the one observer.
func (e *Engine) SetCommitHook(h CommitHook) {
	e.commitMu.Lock()
	defer e.commitMu.Unlock()
	e.commitHook = h
}

// commitHookFor is the locked read of the hook, taken once per transaction.
func (e *Engine) commitHookFor() CommitHook {
	e.commitMu.Lock()
	defer e.commitMu.Unlock()
	return e.commitHook
}

// fireCommit folds a committed batch onto the per-run replay cache and hands it
// to the hook. The cache move happens first, so a reader that starts after the
// hook returns reads the state the batch produced.
func (e *Engine) fireCommit(rows []Event) {
	if len(rows) > 0 {
		e.cacheCommit(rows)
	}
	if h := e.commitHookFor(); h != nil && len(rows) > 0 {
		h(rows)
	}
}

// cacheCommit rolls the cached replay of each run the batch touched forward over
// its rows. A run the cache does not carry is skipped — its next read folds from
// the rows — and a fold that fails drops the run, so the next read answers from
// the journal (the fail-closed arm SPEC-062 MUST names).
//
// A run whose batch rows do not continue its cached state drops as well.
// State.apply only refuses a seq at or below the last one, so a run that grew
// rows from another process between the cached fold and this batch — the journal
// file is shared — folds onto the cached state as if nothing were missing, and
// the RunMaxSeq check then validates that silently incomplete RunState as
// current and serves it (CDT-892 round 2). The seq is the events rowid and is
// shared across runs, so per-run contiguity is a count and not a +1: the run must
// carry exactly the batch's rows between the cached seq and the batch's newest
// one. A row with no seq (a position no committed row of this package carries) is
// the same fall-off. Once a run is dropped, its later rows of the batch find no
// cached state and are skipped: the run's next read folds the whole journal.
func (e *Engine) cacheCommit(rows []Event) {
	byRun := make(map[string][]Event, 4)
	var order []string
	for _, ev := range rows {
		if _, seen := byRun[ev.RunID]; !seen {
			order = append(order, ev.RunID)
		}
		byRun[ev.RunID] = append(byRun[ev.RunID], ev)
	}
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	if e.states == nil {
		e.states = map[string]*State{}
	}
	for _, runID := range order {
		evs := byRun[runID]
		st, ok := e.states[runID]
		if !ok {
			continue
		}
		if !contiguousRows(context.Background(), e, runID, st, evs) {
			delete(e.states, runID)
			continue
		}
		next, err := ReplayFrom(st, evs)
		if err != nil {
			delete(e.states, runID)
			continue
		}
		e.states[runID] = next
	}
}

// contiguousRows reports whether a run's batch rows continue its cached state:
// every row carries a seq above the cached one, and the journal holds no other
// row of the run between the cached seq and the batch's newest one. The count
// walks idx_events_run_seq and decodes no payload, the same shape as RunMaxSeq.
// A count that cannot run is not contiguous: the caller drops the state and the
// run's next read answers from the rows.
func contiguousRows(ctx context.Context, d Doer, runID string, st *State, evs []Event) bool {
	if len(evs) == 0 {
		return true
	}
	newest := evs[0].Seq
	for _, ev := range evs {
		if ev.Seq == 0 || ev.Seq <= st.LastSeq {
			return false
		}
		if ev.Seq > newest {
			newest = ev.Seq
		}
	}
	var n int
	row, err := d.QueryRow(ctx,
		`SELECT COUNT(*) FROM events WHERE run_id = ? AND seq > ? AND seq <= ?`,
		runID, st.LastSeq, newest)
	if err != nil {
		return false
	}
	if err := row.Scan(&n); err != nil {
		return false
	}
	return n == len(evs)
}

// storeState caches one run's replay, dropping the whole cache when it has
// outgrown its bound.
func (e *Engine) storeState(runID string, st *State) {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	if e.states == nil {
		e.states = map[string]*State{}
	}
	if len(e.states) >= stateCacheBound {
		e.states = map[string]*State{}
	}
	e.states[runID] = st
}

// dropState removes one run's cached replay — the fail-closed arm a failed fold
// takes so the next read answers from the rows.
func (e *Engine) dropState(runID string) {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	delete(e.states, runID)
}

// ResetStateCache drops every cached replay. A test seam and the whole-model
// reset SPEC-062 AC4 names for a regressed journal.
func (e *Engine) ResetStateCache() {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	e.states = nil
}

// RunMaxSeq is one run's newest seq — the cheap per-run check a cached replay
// validates against. seq is the events rowid, and idx_events_run_seq covers
// (run_id, seq), so the aggregate is an index walk with no row decoded. 0 is
// the answer for a run the journal carries no rows for.
func RunMaxSeq(ctx context.Context, d Doer, runID string) (int64, error) {
	var max int64
	row, err := d.QueryRow(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM events WHERE run_id = ?`, runID)
	if err != nil {
		return 0, err
	}
	if err := row.Scan(&max); err != nil {
		return 0, err
	}
	return max, nil
}

// ReadStat is one counted journal read (SPEC-055 AC4): the rows a decode
// pulled off the events table, tallied per run.
type ReadStat struct {
	// RunID names the run whose rows a per-run read decoded. It is empty on
	// a read that spans runs, whose rows are counted in PerRun.
	RunID string
	// Rows is the number of rows the read decoded.
	Rows int
	// PerRun tallies the decoded rows by run id on a read that spans runs
	// (AllEvents, EventsAfter). It is nil on a per-run read.
	PerRun map[string]int
}

// ReadHook observes every journal decode through the Engine. It is a test seam
// for the read-count gate (SPEC-055 AC4): the rows a request decoded, not the
// time it took. A read inside a transaction counts too — a serve that appends
// inside a transaction pays for that decode, and the gate must see it.
type ReadHook func(ReadStat)

// SetReadHook installs the read-count seam; a nil hook clears it. The hook
// runs on the reading goroutine and must not call back into the Engine.
func (e *Engine) SetReadHook(h ReadHook) {
	e.readMu.Lock()
	defer e.readMu.Unlock()
	e.readHook = h
}

// readCounter is the counted-decode callback for a read of one run, nil when
// no hook is installed so the read path allocates nothing.
func (e *Engine) readCounter(runID string) func([]Event) {
	e.readMu.Lock()
	h := e.readHook
	e.readMu.Unlock()
	if h == nil {
		return nil
	}
	return func(evs []Event) { h(ReadStat{RunID: runID, Rows: len(evs)}) }
}

// allRunCounter is readCounter for a read that spans runs: every decoded row
// is tallied against its own run.
func (e *Engine) allRunCounter() func([]Event) {
	e.readMu.Lock()
	h := e.readHook
	e.readMu.Unlock()
	if h == nil {
		return nil
	}
	return func(evs []Event) {
		if len(evs) == 0 {
			h(ReadStat{})
			return
		}
		per := make(map[string]int, 8)
		for _, ev := range evs {
			per[ev.RunID]++
		}
		h(ReadStat{Rows: len(evs), PerRun: per})
	}
}

// MaxSeq is the journal's current seq high-water mark. The seq is the events
// table's rowid (schema.sql: AUTOINCREMENT), so the aggregate is O(1) — the
// cheap check every derived fold takes before it reads, and the signal that a
// fresh journal has regressed the seq a cache was folded to.
func MaxSeq(ctx context.Context, d Doer) (int64, error) {
	var max int64
	row, err := d.QueryRow(ctx, "SELECT COALESCE(MAX(seq), 0) FROM events")
	if err != nil {
		return 0, err
	}
	if err := row.Scan(&max); err != nil {
		return 0, err
	}
	return max, nil
}

// Doer is the narrow write/read surface. *Engine (autocommit) and *Tx (inside
// one IMMEDIATE transaction) both satisfy it, so a caller writes its SQL once
// and the transaction boundary stays the caller's choice.
//
// Every Exec/Query method passes the statement through execGuard first. Values
// bind as ? parameters (the skills/lib/sqlq.sh convention); no caller
// interpolates a value into SQL text.
type Doer interface {
	Append(ctx context.Context, ev Event) (int64, error)
	AppendIdempotent(ctx context.Context, ev Event) (seq int64, created bool, err error)
	AppendChecked(ctx context.Context, ev Event) (int64, bool, error)
	Events(ctx context.Context, runID string) ([]Event, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) (*sql.Row, error)
}

var (
	_ Doer = (*Engine)(nil)
	_ Doer = (*Tx)(nil)
)

// Append adds one event and returns its seq. It is the only write path for the
// events table: this package exposes no update, no delete, and no replace.
//
// A side effect goes through AppendIdempotent, not Append, so a replay can find
// the intent it already recorded.
func (e *Engine) Append(ctx context.Context, ev Event) (int64, error) {
	seq, _, err := e.AppendIdempotent(ctx, ev)
	return seq, err
}

// AppendIdempotent appends ev. When ev.IdempotencyKey is already recorded it
// returns that row's seq with created=false and writes nothing (AC3): the
// effect behind the key already happened, so a replay does not repeat it.
//
// The key check and the insert share one IMMEDIATE transaction, so two writers
// cannot both see "absent". The partial unique index idx_events_idem in
// schema.sql is the backstop if that guarantee is ever broken.
func (e *Engine) AppendIdempotent(ctx context.Context, ev Event) (int64, bool, error) {
	var (
		seq     int64
		created bool
	)
	err := e.Transact(ctx, func(tx *Tx) error {
		var err error
		seq, created, err = tx.AppendIdempotent(ctx, ev)
		return err
	})
	return seq, created, err
}

// Events returns every row of one run in seq order.
func (e *Engine) Events(ctx context.Context, runID string) ([]Event, error) {
	return eventsQuery{e.db, e.readCounter(runID)}.get(ctx, runID)
}

// AllEvents returns every row in the journal in seq order, across runs.
func (e *Engine) AllEvents(ctx context.Context) ([]Event, error) {
	return eventsQuery{e.db, e.allRunCounter()}.all(ctx)
}

// EventsAfter returns every row with seq > after, in seq order — the
// read-side cursor the live streams resume from (SPEC-047 M5). A method
// on *Engine only: a stream never runs inside a transaction.
func (e *Engine) EventsAfter(ctx context.Context, after int64) ([]Event, error) {
	return eventsQuery{e.db, e.allRunCounter()}.after(ctx, after)
}

// RunState replays one run's journal into its current state.
//
// The replay is cached (SPEC-062 AC4): the cache is validated against the run's
// newest seq (RunMaxSeq — an index walk that decodes no row), so an unchanged
// run answers from memory and a run that grew folds only the rows appended
// since. A run the cache does not carry, a tail fold that fails, and a run
// whose newest seq moved backwards (a journal that no longer carries those
// rows) all take the full read the cache replaced — the fail-closed arm, never
// a stale answer.
func (e *Engine) runStateReplay(ctx context.Context, runID string) (*State, error) {
	seq, err := RunMaxSeq(ctx, e, runID)
	if err != nil {
		return nil, err
	}
	e.stateMu.Lock()
	st, have := e.states[runID]
	e.stateMu.Unlock()
	if have && st != nil {
		switch {
		case st.LastSeq == seq:
			return st, nil
		case st.LastSeq > seq:
			// A run whose newest seq is behind the cached replay is a journal
			// that no longer holds those rows: answer from the rows.
			e.dropState(runID)
		default:
			if next, ok := e.foldTail(ctx, runID, st, seq); ok {
				return next, nil
			}
		}
	}
	events, err := e.Events(ctx, runID)
	if err != nil {
		return nil, err
	}
	replayed, err := Replay(events)
	if err != nil {
		e.dropState(runID)
		return nil, err
	}
	e.storeState(runID, replayed)
	return replayed, nil
}

// RunState replays one run and journals each duplicate-outcome anomaly once.
// The repair is an append-only read-side effect: the rows already in the
// journal are never rewritten, and the returned projection includes it.
func (e *Engine) RunState(ctx context.Context, runID string) (*State, error) {
	st, err := e.runStateReplay(ctx, runID)
	if err != nil {
		return nil, err
	}
	changed, err := e.repairReplayAnomalies(ctx, st)
	if err != nil {
		return nil, err
	}
	if !changed && len(st.ReplayAnomalies) == 0 {
		return st, nil
	}
	events, err := e.Events(ctx, runID)
	if err != nil {
		return nil, err
	}
	replayed, err := Replay(events)
	if err != nil {
		e.dropState(runID)
		return nil, err
	}
	e.storeState(runID, replayed)
	return replayed, nil
}

// foldTail rolls one cached replay forward over the run's rows above `from`.
// ok is false on any failure — a read that failed, a replay that refused a row,
// and an empty tail — and the caller takes the full read.
func (e *Engine) foldTail(ctx context.Context, runID string, base *State, max int64) (*State, bool) {
	tail, err := eventsQuery{e.db, e.readCounter(runID)}.runAfter(ctx, runID, base.LastSeq)
	if err != nil || len(tail) == 0 {
		return nil, false
	}
	next, err := ReplayFrom(base, tail)
	if err != nil {
		e.dropState(runID)
		return nil, false
	}
	if tail[len(tail)-1].Seq > max {
		// The tail runs past the seq the check read: the journal moved while
		// the fold ran. Serve the fold (every row in it is committed and legal)
		// and let the next read validate against the newer seq.
		e.dropState(runID)
		return next, true
	}
	e.storeState(runID, next)
	return next, true
}

// ExecContext runs a guarded statement outside a transaction.
func (e *Engine) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := execGuard(query); err != nil {
		return nil, err
	}
	res, err := e.db.ExecContext(ctx, query, args...)
	return res, wrapBusy(err)
}

// QueryContext runs a guarded query.
func (e *Engine) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := execGuard(query); err != nil {
		return nil, err
	}
	rows, err := e.db.QueryContext(ctx, query, args...)
	return rows, wrapBusy(err)
}

// QueryRow runs a guarded single-row query.
func (e *Engine) QueryRow(ctx context.Context, query string, args ...any) (*sql.Row, error) {
	if err := execGuard(query); err != nil {
		return nil, err
	}
	return e.db.QueryRowContext(ctx, query, args...), nil
}

// Transact runs fn inside one BEGIN IMMEDIATE transaction on a single
// connection: the write lock is taken at BEGIN, so a state check and the event
// that changes that state are atomic against every other writer.
//
// fn must not call the Engine that opened the transaction: the pool is one
// connection wide (single-writer discipline), so a nested call would wait on
// the busy timeout instead of joining the transaction. fn returns an error to
// roll back, which is what makes "invalid transition, nothing written" true.
func (e *Engine) Transact(ctx context.Context, fn func(tx *Tx) error) error {
	rows, err := e.transact(ctx, fn)
	if err != nil {
		return err
	}
	// The COMMIT landed and the write connection is back in the pool, so every
	// row the transaction appended is readable: this is where the commit write
	// hook fires (SPEC-062 AC4). A transaction that rolled back returned an
	// error above and fires nothing.
	e.fireCommit(rows)
	return nil
}

// transact is Transact's transaction: it owns the connection and answers the
// rows the committed transaction appended, so the caller fires the hook after
// the connection is released.
func (e *Engine) transact(ctx context.Context,
	fn func(tx *Tx) error) ([]Event, error) {
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return nil, wrapBusy(err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, wrapBusy(err)
	}
	committed := false
	defer func() {
		if !committed {
			// Best effort: a failed COMMIT or a fn error already left a dead
			// transaction, and closing the connection drops it.
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	tx := &Tx{conn: conn, eng: e, watch: e.commitHookFor() != nil}
	if err := fn(tx); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, wrapBusy(err)
	}
	committed = true
	return tx.recorded, nil
}

// Tx is a journal transaction. It is a Doer: appends and lease writes inside it
// commit together, or not at all.
type Tx struct {
	conn *sql.Conn
	// eng is the engine the transaction runs on — the read-count seam's owner
	// (Engine.SetReadHook), so a transaction's own decode is counted like any
	// other. The zero value has none and takes the nil path.
	eng *Engine
	// watch is the commit-hook flag the transaction was opened with, and
	// recorded the rows it appended (SPEC-062 AC4). Only rows a created append
	// landed are recorded: an idempotency replay wrote nothing.
	watch    bool
	recorded []Event
}

// Append adds one event inside the transaction.
func (t *Tx) Append(ctx context.Context, ev Event) (int64, error) {
	seq, _, err := t.AppendIdempotent(ctx, ev)
	return seq, err
}

// AppendIdempotent appends inside the transaction, with the same key rule as
// Engine.AppendIdempotent.
func (t *Tx) AppendIdempotent(ctx context.Context, ev Event) (int64, bool, error) {
	if err := ev.Validate(); err != nil {
		return 0, false, err
	}

	if ev.IdempotencyKey != "" {
		var seq int64
		row := t.conn.QueryRowContext(ctx,
			`SELECT seq FROM events WHERE idempotency_key = ?`, ev.IdempotencyKey)
		switch err := row.Scan(&seq); {
		case err == nil:
			return seq, false, nil
		case !errors.Is(err, sql.ErrNoRows):
			return 0, false, wrapBusy(err)
		}
	}

	card := ev.cardBindArgs()
	if len(card) != cardArgCount {
		return 0, false, fmt.Errorf("%w: card reference carries %d values, schema binds %d",
			ErrInvalid, len(card), cardArgCount)
	}
	args := make([]any, 0, eventBindCount)
	args = append(args, ev.TS, ev.RunID, string(ev.Kind), string(ev.Payload), nil)
	if ev.IdempotencyKey != "" {
		args[keyIndex] = ev.IdempotencyKey
	}
	args = append(args, card...)
	if len(args) != eventBindCount {
		return 0, false, fmt.Errorf("%w: %d bind values, statement binds %d",
			ErrInvalid, len(args), eventBindCount)
	}

	res, err := t.conn.ExecContext(ctx, insertEventSQL, args...)
	if err != nil {
		if isUniqueIndex(err) {
			return 0, false, fmt.Errorf("%w: %s", ErrDuplicateKey, ev.IdempotencyKey)
		}
		return 0, false, wrapBusy(err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return 0, false, wrapBusy(err)
	}
	if t.watch {
		// The commit write hook's batch (SPEC-062 AC4): this transaction created
		// the row, so the hook sees it with its seq.
		ev.Seq = seq
		t.recorded = append(t.recorded, ev)
	}
	return seq, true, nil
}

// insertEventSQL binds ts, run_id, kind, payload_json, idempotency_key, then
// exactly the cardColumns, in order.
const insertEventSQL = `INSERT INTO events
    (ts, run_id, kind, payload_json, idempotency_key, card_path, card_ts, card_run_id)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?)`

// cardArgCount is the compile-time statement that a row carries exactly the
// three card reference columns and nothing else.
const cardArgCount = len(cardColumns)

// eventBindCount is the width of one event row: four required columns, one key,
// and the card reference.
const eventBindCount = 5 + cardArgCount

// keyIndex is the position of idempotency_key in the bind list: NULL when the
// event carries no external effect.
const keyIndex = 4

// Events returns one run's rows inside the transaction (read-your-writes).
// The read-count seam counts it: a serve that appends inside a transaction
// decodes the run's rows to check the append, and SPEC-055 AC4 counts that
// decode as the read it is.
func (t *Tx) Events(ctx context.Context, runID string) ([]Event, error) {
	return eventsQuery{q: t.conn, count: t.readCounter(runID)}.get(ctx, runID)
}

// readCounter is Engine.readCounter for a transaction read. A Tx built with no
// engine — the zero value a surface test reflects over — counts nothing.
func (t *Tx) readCounter(runID string) func([]Event) {
	if t.eng == nil {
		return nil
	}
	return t.eng.readCounter(runID)
}

// AppendChecked appends only if the event is legal for the state its
// predecessors build. The candidate is replayed against the run's rows inside
// the same IMMEDIATE transaction, so an illegal transition is refused before
// the insert and the transaction writes nothing.
//
// A key that is already recorded is the replay case, not an error: the
// effect behind it happened (AC3). Find the row; write nothing.
//
// Replay is the state machine: this is the one place transition legality is
// checked, so the append path and the recovery path cannot disagree (AC1).
func (t *Tx) AppendChecked(ctx context.Context, ev Event) (int64, bool, error) {
	events, err := t.Events(ctx, ev.RunID)
	if err != nil {
		return 0, false, err
	}
	// A key that is already recorded is the replay case, not an error: the
	// effect behind it happened (AC3). Find the row; write nothing.
	if ev.IdempotencyKey != "" {
		for _, e := range events {
			if e.IdempotencyKey == ev.IdempotencyKey {
				return e.Seq, false, nil
			}
		}
	}
	if _, err := ReplayFrom(nil, append(append([]Event(nil), events...), ev)); err != nil {
		return 0, false, err
	}
	return t.AppendIdempotent(ctx, ev)
}

// AppendChecked is the autocommit form of Tx.AppendChecked: the replay check and
// the insert share one transaction.
func (e *Engine) AppendChecked(ctx context.Context, ev Event) (int64, bool, error) {
	var (
		seq     int64
		created bool
	)
	err := e.Transact(ctx, func(tx *Tx) error {
		var err error
		seq, created, err = tx.AppendChecked(ctx, ev)
		return err
	})
	return seq, created, err
}

// ExecContext runs a guarded statement inside the transaction.
func (t *Tx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := execGuard(query); err != nil {
		return nil, err
	}
	res, err := t.conn.ExecContext(ctx, query, args...)
	return res, wrapBusy(err)
}

// QueryContext runs a guarded query inside the transaction.
func (t *Tx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := execGuard(query); err != nil {
		return nil, err
	}
	rows, err := t.conn.QueryContext(ctx, query, args...)
	return rows, wrapBusy(err)
}

// QueryRow runs a guarded single-row query inside the transaction.
func (t *Tx) QueryRow(ctx context.Context, query string, args ...any) (*sql.Row, error) {
	if err := execGuard(query); err != nil {
		return nil, err
	}
	return t.conn.QueryRowContext(ctx, query, args...), nil
}

const selectEventsSQL = `SELECT seq, ts, run_id, kind, payload_json,
         idempotency_key, card_path, card_ts, card_run_id
    FROM events`

// eventsQuery reads rows over any queryer (pool or transaction connection).
// count is the read-count seam of Engine.SetReadHook: every read site passes
// one, Tx.Events included, so a transaction's own decode is counted like any
// other. It is nil only where no hook is installed — no hook on the Engine, or
// a Tx built with no engine.
type eventsQuery struct {
	q     queryer
	count func([]Event)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (eq eventsQuery) scan(rows *sql.Rows) ([]Event, error) {
	var out []Event
	for rows.Next() {
		var (
			ev      Event
			kind    sql.NullString
			payload string
			key     sql.NullString
			cp      sql.NullString
			cts     sql.NullString
			crid    sql.NullString
		)
		if err := rows.Scan(&ev.Seq, &ev.TS, &ev.RunID, &kind, &payload,
			&key, &cp, &cts, &crid); err != nil {
			return nil, wrapBusy(err)
		}
		ev.Kind = Kind(kind.String)
		ev.Payload = []byte(payload)
		ev.IdempotencyKey = key.String
		if cp.Valid && cts.Valid && crid.Valid {
			ev.Card = &CardRef{Path: cp.String, TS: cts.String, RunID: crid.String}
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapBusy(err)
	}
	if eq.count != nil {
		eq.count(out)
	}
	return out, nil
}

func (eq eventsQuery) get(ctx context.Context, runID string) ([]Event, error) {
	if runID == "" {
		return nil, fmt.Errorf("%w: run_id is required", ErrInvalid)
	}
	rows, err := eq.q.QueryContext(ctx, selectEventsSQL+` WHERE run_id = ? ORDER BY seq ASC`, runID)
	if err != nil {
		return nil, wrapBusy(err)
	}
	defer rows.Close()
	return eq.scan(rows)
}

func (eq eventsQuery) all(ctx context.Context) ([]Event, error) {
	rows, err := eq.q.QueryContext(ctx, selectEventsSQL+` ORDER BY seq ASC`)
	if err != nil {
		return nil, wrapBusy(err)
	}
	defer rows.Close()
	return eq.scan(rows)
}

// after reads the tail of the journal. seq starts at 1, so a cursor of 0 (or a
// negative one) reads from the head, and a cursor at or past the last seq
// returns no rows and no error.
func (eq eventsQuery) after(ctx context.Context, after int64) ([]Event, error) {
	rows, err := eq.q.QueryContext(ctx, selectEventsSQL+` WHERE seq > ? ORDER BY seq ASC`, after)
	if err != nil {
		return nil, wrapBusy(err)
	}
	defer rows.Close()
	return eq.scan(rows)
}

// runAfter reads one run's tail: the rows above `after`, in seq order. It is
// the per-run read a cached replay folds forward (SPEC-062 AC4), counted
// through the read hook like every other decode.
func (eq eventsQuery) runAfter(ctx context.Context, runID string, after int64) ([]Event, error) {
	if runID == "" {
		return nil, fmt.Errorf("%w: run_id is required", ErrInvalid)
	}
	rows, err := eq.q.QueryContext(ctx,
		selectEventsSQL+` WHERE run_id = ? AND seq > ? ORDER BY seq ASC`, runID, after)
	if err != nil {
		return nil, wrapBusy(err)
	}
	defer rows.Close()
	return eq.scan(rows)
}

// execGuard is enforcement layer 2 of the append-only rule (layer 1 is the
// absence of any mutation call in this package; layer 3 is the SQLite triggers
// in schema.sql). It refuses every statement that writes the events table, and
// every statement that changes table structure, and it guards queries too,
// because SQLite answers
// `WITH d AS (DELETE FROM events RETURNING *) SELECT * FROM d`.
func execGuard(query string) error {
	normalized := stripQuotedText(query)
	for _, g := range []struct {
		re   *regexp.Regexp
		what string
	}{
		{eventsWriteRE, "writes events"},
		{structureRE, "changes table structure"},
	} {
		loc := g.re.FindStringIndex(normalized)
		if loc == nil {
			continue
		}
		return fmt.Errorf("%w: refused statement %s: %.60s", ErrAppendOnly, g.what,
			strings.Join(strings.Fields(normalized[loc[0]:]), " "))
	}
	return nil
}

// eventsWriteRE matches a statement that writes, replaces, drops, alters, or
// triggers the events table, in any schema. The distance bound keeps the match
// on the target of the verb.
var eventsWriteRE = regexp.MustCompile(
	`(?is)\b(update|delete\s+from|truncate\s+table|replace\s+into|insert\s+into|` +
		`drop\s+table|alter\s+table|create\s+trigger)\b[\s\S]{0,48}?\bevents\b`)

// structureRE is the blocklist for DDL: append-only covers the shape of the
// journal as well as its rows, so DROP and ALTER are refused on any table, not
// only on events. Layer 3 cannot cover them — SQLite has no DROP or ALTER
// trigger — so this pattern is the only defence, and it is unconditional.
var structureRE = regexp.MustCompile(`(?is)\b(drop|alter)\b`)

// stripQuotedText normalises quoting so the guard matches a statement's targets
// and not its text:
//
//   - a single-quoted string literal keeps its delimiters and loses its
//     contents, so a value that merely mentions "events" is not a write target;
//   - a double-quoted or backtick identifier loses its delimiters and keeps its
//     text, so DROP TABLE "events" resolves to the plain name the patterns
//     match. SQLite reads a double-quoted token as an identifier first, so a
//     value written that way is a value this guard refuses; write values in
//     single quotes.
func stripQuotedText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '\'':
			b.WriteByte(c)
			for i++; i < len(s); i++ {
				b.WriteByte(' ')
				if s[i] == '\'' {
					break
				}
			}
		case '"', '`':
			for i++; i < len(s) && s[i] != c; i++ {
				b.WriteByte(s[i])
			}
			if i < len(s) {
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// isUniqueIndex reports a UNIQUE constraint failure behind the idempotency key.
func isUniqueIndex(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") &&
		strings.Contains(msg, "idempotency_key")
}

// wrapBusy labels SQLite lock contention so a caller can retry the whole call.
func wrapBusy(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrBusy) || errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if msg := err.Error(); strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "SQLITE_BUSY") {
		return fmt.Errorf("%w: %v", ErrBusy, err)
	}
	return err
}

// init asserts the bind-width contract: the statement, the row, and the card
// reference must stay the same width as the schema.
func init() {
	if n := strings.Count(insertEventSQL, "?"); n != eventBindCount {
		panic(fmt.Sprintf("journal: insert binds %d placeholders, event row is %d wide", n, eventBindCount))
	}
}
