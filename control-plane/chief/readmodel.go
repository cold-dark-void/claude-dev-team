package chief

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The Chief's read model (SPEC-062 AC4).
//
// The 2026-12-21 incident (chiefd 0.9.59, v2.10.16, 48 runs, 3 active) measured
// GET /v1/runs at 6.2–7.6 s and GET /v1/halts at 5.9–6.0 s, with a repeated
// request no faster than the first. The board cache (SPEC-044 ### CDT-822 AC7)
// already carried the replayed state per run, so the cost that survived it was
// the rest of the serve: the card-link law of every ledger card of every served
// row, which read the linked run's whole journal through Engine.RunState, and
// the acknowledgment and page records, which every serve re-read from disk.
//
// The read model is the layer that owns those derived answers:
//
//   - the journal side: the per-run replay (control-plane/journal Engine.RunState)
//     and the board fold, updated on every committed append through the engine's
//     commit write hook and validated against journal.MaxSeq on every serve;
//   - the ledger side: the parsed decision-card set of one ledger and the
//     provenance verdict of each of its cards, kept while the ledger's on-disk
//     state and the journal's seq high-water have not moved;
//   - the record side: the acknowledgment set (SPEC-045 ### CDT-888 AC4) and the
//     page record's delivered set (SPEC-044 M9), each kept while its file has
//     not moved.
//
// Every one of these answers is memoized on the on-disk state of the record it
// folds — the pattern the store-title memo (SPEC-045 ### CDT-789 AC1) and the
// master-ref state (SPEC-044 ### CDT-822 AC2) already use. A plugin card appended
// to a ledger moves that file's size (the ledger is append-only, SPEC-033 M13),
// a journal append moves the seq high-water, and the very next serve re-proves
// the answer: the freshness bound stays one serve. A memo the model cannot key,
// read, or prove is dropped and answered by the read it replaced.

// readModel is the Chief's derived-answer store. Guarded by mu: a commit-hook
// update and a serve never interleave.
type readModel struct {
	mu sync.Mutex

	// journalSeq is the seq high-water the ledger answers were proved against,
	// and seqKnown says it has been read at all.
	journalSeq int64
	seqKnown   bool

	// ledgers memoizes one ledger file: its parsed cards and the provenance
	// verdict of each, proved against journalSeq.
	ledgers map[string]*ledgerMemo

	// ack and delivered are the two record-set answers a serve folds.
	// delivered is tailed, never re-folded: the page record grows on every
	// page, so the memo carries the byte offset it read through (SPEC-062
	// ### CDT-897 AC2).
	ack       *ackMemo
	delivered *pageMemo

	// halts is the halt fold the board answers, proved against the journal
	// seq it ran at (SPEC-062 ### CDT-897 AC2).
	halts *haltMemo

	// snapshots records the newest seq stored for one run, so a terminal run's
	// snapshot is written once per seq and not once per serve.
	snapshots map[string]int64
}

// ledgerMemo is one ledger file's memoized answers: the file's on-disk state,
// the journal seq the provenance verdicts were proved against, and one entry per
// readable card.
type ledgerMemo struct {
	size  int64
	mtime time.Time
	seq   int64
	cards []ledgerCardEntry
}

// ledgerCardEntry is one card of a ledger and the provenance verdict its link
// earned at ledgerMemo.seq (SPEC-044 ### CDT-854 AC1/AC3): `stand` is false for
// an operator/actor card the journal cannot link, which every reading built on
// the walk ignores.
type ledgerCardEntry struct {
	card  decisionCard
	stand bool
}

// ackMemo is the acknowledgment record's answer with the record's on-disk state.
type ackMemo struct {
	size  int64
	mtime time.Time
	set   ackSet
}

// pageMemo is the page record's answer with the state it was read to: the
// delivered set, each halt's last recorded outcome, and the byte offset the
// record was parsed through. The record is append-only (record-ownership
// row 15), so the answer moves by parsing only the bytes past `read`; a record
// that shrank below `read` is parsed again from 0 (SPEC-062 ### CDT-897 AC2).
type pageMemo struct {
	read int64
	set  map[notifyKey]bool
	last map[notifyKey]pageOutcome
}

// pageOutcome is one halt's last outcome line: the stamp the record carries,
// the delivered flag, and the channel's error. The stamp is the page scan's
// last attempt, so the retry cadence stands across a restart with no second
// record (SPEC-062 ### CDT-897 AC4).
type pageOutcome struct {
	ts        time.Time
	delivered bool
	err       string
}

// pageRecord is one read of the page record through the model.
type pageRecord struct {
	// delivered is the set of halts whose page closed delivered.
	delivered map[notifyKey]bool
	// last is each halt's last recorded outcome, absent for a halt the record
	// carries no outcome line for.
	last map[notifyKey]pageOutcome
}

// haltMemo is the halt fold the read model serves, proved against the journal
// seq the fold ran at and the board cursor it folded (SPEC-062 ### CDT-897 AC2).
// The cursor is the memo's real key: the seq high-water can run ahead of the
// board — an external append that lands between a refresh's `MaxSeq` read and
// its return is recorded by `noteJournalSeq` and adopted only by the next
// refresh — so a memo keyed on the seq alone can carry the stale board's rows.
// A cursor mismatch drops the memo, the fail-safe direction: never a stale set.
type haltMemo struct {
	seq    int64
	cursor int64
	rows   []HaltReport
}

// fileState is one file's on-disk state: size and modification time, and false
// for a file that cannot be stated. A record the model cannot state is answered
// by the read it replaced, never by a stale memo. The state pair is the shared
// one (agent.FileState) — the same signal the ledger memo and the master-ref memo
// key on, so every memo in the control plane invalidates on one rule.
func fileState(path string) (int64, time.Time, bool) {
	return agent.FileState(path)
}

// observeCommit is the engine's commit write hook (SPEC-062 AC4): the read
// model's write-through. Rows a transaction committed move the board fold
// forward at once, and every ledger provenance answer is dropped, because a new
// row can be the link an operator card was missing.
//
// It runs on the writing goroutine, after the COMMIT and after the journal
// released its write connection, so every row it names is readable.
func (c *Chief) observeCommit(rows []journal.Event) {
	if len(rows) == 0 {
		return
	}
	c.foldBoardCommit(rows)
	c.rm.mu.Lock()
	c.rm.ledgers = nil
	c.rm.mu.Unlock()
}

// foldBoardCommit rolls the board cache forward over the rows one transaction
// committed. It moves the cache only over rows that continue its cursor, so a
// row appended by another process in between is adopted by the next serve's tail
// read, never skipped: the cursor is the cache's own contract (SPEC-044
// ### CDT-822 AC7).
func (c *Chief) foldBoardCommit(rows []journal.Event) {
	bc := &c.board
	bc.mu.Lock()
	defer bc.mu.Unlock()
	if bc.entries == nil {
		return
	}
	for _, ev := range rows {
		if ev.Seq != bc.cursor+1 {
			// Out of order (another writer landed between the commits): leave
			// the tail to the next serve's read.
			return
		}
		e := bc.entries[ev.RunID]
		if e == nil {
			// A run the cache has never carried: the next serve folds it from
			// the tail read, the cold path it already takes.
			return
		}
		st, err := journal.ReplayFrom(e.st, []journal.Event{ev})
		if err != nil {
			bc.resetLocked()
			return
		}
		e.st = st
		e.fold([]journal.Event{ev})
		bc.cursor = ev.Seq
	}
}

// noteJournalSeq moves the model to the journal's current seq high-water and
// drops the ledger answers the journal has moved past. A regressed seq is a
// fresh journal under the same engine: every answer folded against the journal
// that is gone is dropped (the fail-closed arm SPEC-062 MUST names).
func (c *Chief) noteJournalSeq(max int64) {
	c.rm.mu.Lock()
	defer c.rm.mu.Unlock()
	if c.rm.seqKnown && max < c.rm.journalSeq {
		c.rm.journalSeq = max
		c.rm.seqKnown = true
		c.rm.ledgers = nil
		c.rm.halts = nil
		return
	}
	if c.rm.seqKnown && max == c.rm.journalSeq {
		return
	}
	c.rm.journalSeq = max
	c.rm.seqKnown = true
	c.rm.ledgers = nil
	c.rm.halts = nil
}

// journalSeqNow is the seq high-water the ledger answers prove against, read
// through the journal's own O(1) aggregate (journal.MaxSeq). A read that failed
// answers false and the caller proves its cards on the uncached path.
func (c *Chief) journalSeqNow(ctx context.Context) (int64, bool) {
	max, err := journal.MaxSeq(ctx, c.eng)
	if err != nil {
		return 0, false
	}
	c.noteJournalSeq(max)
	c.rm.mu.Lock()
	defer c.rm.mu.Unlock()
	return c.rm.journalSeq, true
}

// ledgerCards is one ledger file's parsed cards with their provenance verdicts,
// memoized on the file's on-disk state and the journal seq. A file that cannot
// be stated, and a ledger whose verdicts cannot be proved, are read on the
// uncached path — the smaller walk the reader has always taken, never a wider
// answer.
func (c *Chief) ledgerCards(ctx context.Context, path, ledgerTicket string,
	links *cardLinks) []ledgerCardEntry {
	size, mtime, ok := fileState(path)
	if !ok {
		return c.proveLedger(ctx, path, ledgerTicket, links)
	}
	seq, seqOK := c.journalSeqNow(ctx)
	c.rm.mu.Lock()
	memo := c.rm.ledgers[path]
	if memo != nil && memo.size == size && memo.mtime.Equal(mtime) && memo.seq == seq && seqOK {
		cards := memo.cards
		c.rm.mu.Unlock()
		return cards
	}
	c.rm.mu.Unlock()

	cards := c.proveLedger(ctx, path, ledgerTicket, links)
	if !seqOK {
		return cards
	}
	c.rm.mu.Lock()
	if c.rm.ledgers == nil {
		c.rm.ledgers = map[string]*ledgerMemo{}
	}
	c.rm.ledgers[path] = &ledgerMemo{size: size, mtime: mtime, seq: seq, cards: cards}
	c.rm.mu.Unlock()
	return cards
}

// proveLedger reads one ledger and answers its readable cards with the
// provenance verdict of each. The read, the skip rules, and the fail-closed arms
// are foldLedgerCards' — one file of them.
func (c *Chief) proveLedger(ctx context.Context, path, ledgerTicket string,
	links *cardLinks) []ledgerCardEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []ledgerCardEntry
	for _, line := range splitJSONLLines(string(raw)) {
		var card decisionCard
		if jsonUnmarshal([]byte(line), &card) != nil {
			continue
		}
		stand := true
		if !links.serveVerbatim() && agent.CardNeedsLink(card.DecidedBy, card.Actor) {
			stand = links.linkForLedger(ledgerTicket, card.RunID).
				CardStands(card.DecidedBy, card.Actor, card.TS, card.CorrectionSeq)
		}
		out = append(out, ledgerCardEntry{card: card, stand: stand})
	}
	return out
}

// ackedKeysMemoized is the acknowledgment record read through the model: one read
// of the record per change of the record, so a board poll costs it nothing
// (SPEC-062 AC4, the ### CDT-822 AC2 cost law the record's own design names).
// Every failure is the smaller set, the same reading ackedKeys gives: a missing
// record acknowledges nothing.
func (c *Chief) ackedKeysMemoized() ackSet {
	path, err := c.ackPath()
	if err != nil {
		return ackSet{}
	}
	size, mtime, ok := fileState(path)
	if !ok {
		return c.ackedKeys()
	}
	c.rm.mu.Lock()
	memo := c.rm.ack
	if memo != nil && memo.size == size && memo.mtime.Equal(mtime) {
		set := memo.set
		c.rm.mu.Unlock()
		return set
	}
	c.rm.mu.Unlock()

	set := c.readAckedKeys(path)
	if set == nil {
		// The record could not be read: the smaller answer, uncached, so the
		// next serve reads it again.
		return ackSet{}
	}
	c.rm.mu.Lock()
	c.rm.ack = &ackMemo{size: size, mtime: mtime, set: set}
	c.rm.mu.Unlock()
	return set
}

// deliveredKeysMemoized is the page record's delivered set read through the
// model (SPEC-062 AC4, ### CDT-897 AC2): the record the halt scan appends to,
// tailed from the offset the model last read it to. A record that cannot be
// read answers the error the read answers, so GET /v1/halts and the scan keep
// their refusal.
func (c *Chief) deliveredKeysMemoized() (map[notifyKey]bool, error) {
	rec, err := c.pageRecordMemoized()
	if err != nil {
		return nil, err
	}
	return rec.delivered, nil
}

// pageRecordMemoized reads the page record through the model (SPEC-062
// ### CDT-897 AC1/AC2). The record is append-only (record-ownership row 15), so
// a record the model has read to its end parses only the bytes appended since:
// an unchanged record costs no read of it at all, and a record that shrank
// below the model's offset is read again from 0. A record the model cannot
// state is read whole — the read this one replaces, never a stale answer.
//
// Movement is detected on the record's size alone: a byte-for-byte identical
// size is read as an unchanged record, with no mtime check. Row 15 makes that
// sound — the record is append-only-merge, so a rewrite that kept the size is
// out of contract, and the only in-contract movements are an append (the tail
// read) and a truncation (the size-shrink arm). The old (size, mtime) key is
// what the incident paid for: the halt scan's own append moved the mtime on
// every tick, so the memo never stood and the whole 1.26 GB record was parsed
// per serve.
func (c *Chief) pageRecordMemoized() (pageRecord, error) {
	path, err := c.notifyPath()
	if err != nil {
		return pageRecord{}, err
	}
	size, _, ok := fileState(path)
	from := int64(0)
	base := pageRecord{delivered: map[notifyKey]bool{}, last: map[notifyKey]pageOutcome{}}
	if memo := c.pageMemo(); memo != nil {
		switch {
		case !ok:
			// The record cannot be stated: read it whole, the read the memo
			// replaced.
			from = 0
		case size == memo.read:
			// Unchanged since the last read: the answer is the memo, and no
			// byte of the record is touched.
			return pageRecord{delivered: memo.set, last: memo.last}, nil
		case size > memo.read:
			from = memo.read
			base = pageRecord{delivered: copyPageMap(memo.set),
				last: copyPageMap(memo.last)}
		default:
			// A record shorter than the offset the model read to is a
			// truncated one: read it again from 0 (SPEC-062 AC2).
			from = 0
		}
	}
	rec, read, err := c.readPageRecord(path, from, base)
	if err != nil {
		return pageRecord{}, err
	}
	c.rm.mu.Lock()
	c.rm.delivered = &pageMemo{read: read, set: rec.delivered, last: rec.last}
	c.rm.mu.Unlock()
	return rec, nil
}

// pageMemo copies the page record's memo. A nil is a record the model has
// never read.
func (c *Chief) pageMemo() *pageMemo {
	c.rm.mu.Lock()
	defer c.rm.mu.Unlock()
	return c.rm.delivered
}

// readPageRecord reads the page record at path from byte `from`, folding every
// whole line it finds onto base, and answers the offset it consumed through. A
// trailing partial line is left unconsumed, so the append that completes it is
// parsed by the next read — the crash-window rule readJSONL applies to the whole
// file, carried to the tail. Every byte this read pulls off the record is
// counted through the read-byte seam (SPEC-062 ### CDT-897 AC1).
func (c *Chief) readPageRecord(path string, from int64,
	base pageRecord) (pageRecord, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			// A missing record is an empty record, the reading readJSONL gives.
			return base, 0, nil
		}
		return pageRecord{}, 0, fmt.Errorf("chief: read %s: %w", notifyRelPath, err)
	}
	defer f.Close()
	if from > 0 {
		if _, err := f.Seek(from, io.SeekStart); err != nil {
			return pageRecord{}, 0, fmt.Errorf("chief: read %s: %w", notifyRelPath, err)
		}
	}
	chunk, err := io.ReadAll(f)
	if err != nil {
		return pageRecord{}, 0, fmt.Errorf("chief: read %s: %w", notifyRelPath, err)
	}
	c.countPageRead(len(chunk))
	consumed := int64(0)
	if n := bytes.LastIndexByte(chunk, '\n'); n >= 0 {
		consumed = int64(n + 1)
	}
	for _, line := range splitJSONLLines(string(chunk[:consumed])) {
		var rec notifyRecord
		if jsonUnmarshal([]byte(line), &rec) != nil {
			continue
		}
		applyPageOutcome(rec, base.last, base.delivered)
	}
	return base, from + consumed, nil
}

// applyPageOutcome folds one record line's outcome onto a page reading: the
// halt's last recorded outcome, and the delivered set when the page closed
// delivered. A line that is not an outcome moves nothing. An un-stamped outcome
// proves no attempt time: the halt stays due, which is the record's
// at-least-once posture. It is the one decode of the record's outcome rule,
// read by the tail read and by the append that rolls the memo forward.
func applyPageOutcome(rec notifyRecord, last map[notifyKey]pageOutcome,
	delivered map[notifyKey]bool) {
	if rec.Kind != "outcome" {
		return
	}
	ts, terr := journal.ParseTS(rec.TS)
	if terr != nil {
		ts = time.Time{}
	}
	key := notifyKey{RunID: rec.RunID, Seq: rec.HaltSeq}
	last[key] = pageOutcome{ts: ts, delivered: rec.Delivered, err: rec.Error}
	if rec.Delivered {
		delivered[key] = true
	}
}

// observePageAppend rolls the page memo forward over one append this process
// made (SPEC-062 ### CDT-897 AC2), so the very next serve sees the outcome with
// no read of the record. A memo the append did not continue — a record that
// moved under the model, a record it never read — is left for the next read to
// tail. The memo's sets are shared with readers, so the roll writes new ones.
func (c *Chief) observePageAppend(path string, rec notifyRecord, n int) {
	size, _, ok := fileState(path)
	if !ok {
		return
	}
	c.rm.mu.Lock()
	defer c.rm.mu.Unlock()
	m := c.rm.delivered
	if m == nil || m.read+int64(n) != size {
		return
	}
	next := &pageMemo{read: size,
		set: copyPageMap(m.set), last: copyPageMap(m.last)}
	applyPageOutcome(rec, next.last, next.set)
	c.rm.delivered = next
}

// copyPageMap copies one of the page memo's maps for a roll-forward write: the
// memo's sets are shared with readers, so every roll builds new ones.
func copyPageMap[V any](in map[notifyKey]V) map[notifyKey]V {
	out := make(map[notifyKey]V, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// notePageAttempt stamps one halt's page attempt in the model (SPEC-062
// ### CDT-897 AC4): a retry whose outcome is unchanged appends no record line,
// so the attempt that bounds the next retry lives here, and the page scan does
// not page on every tick. The memo's sets are shared with readers, so the stamp
// writes a new memo.
func (c *Chief) notePageAttempt(runID string, seq int64, now time.Time) {
	key := notifyKey{RunID: runID, Seq: seq}
	c.rm.mu.Lock()
	defer c.rm.mu.Unlock()
	m := c.rm.delivered
	if m == nil {
		return
	}
	next := &pageMemo{read: m.read,
		set: copyPageMap(m.set), last: copyPageMap(m.last)}
	prev := next.last[key]
	prev.ts = now
	next.last[key] = prev
	c.rm.delivered = next
}

// PageReadStat is one counted read of the page record (SPEC-062 ### CDT-897
// AC1): the bytes a read pulled off it.
type PageReadStat struct {
	// Bytes is the number of record bytes the read decoded.
	Bytes int
}

// PageReadHook observes every page-record read through the Chief. It is a test
// seam for the read-byte gate (SPEC-062 ### CDT-897 AC1/AC3): the bytes a warm
// serve and a warm watch pass decoded, never the time they took.
type PageReadHook func(PageReadStat)

// SetPageReadHook installs the page record's read-byte seam; a nil hook clears
// it. It is the record side of the journal's read-count seam (SPEC-055 AC4):
// the proof asserts a warm read decodes no byte of the record, never that it
// timed well. The hook runs on the reading goroutine and must not call back
// into the Chief.
func (c *Chief) SetPageReadHook(h PageReadHook) {
	c.pageMu.Lock()
	c.pageHook = h
	c.pageMu.Unlock()
}

// countPageRead reports one read's bytes off the page record to the seam.
func (c *Chief) countPageRead(n int) {
	if n == 0 {
		return
	}
	c.pageMu.Lock()
	h := c.pageHook
	c.pageMu.Unlock()
	if h != nil {
		h(PageReadStat{Bytes: n})
	}
}

// haltModelRows is GET /v1/halts' fold served from the read model: the halt
// rows the board fold carries, memoized on the journal seq the fold ran at and
// the board cursor it folded, so a warm serve copies the answer instead of
// re-walking the model (SPEC-062 ### CDT-897 AC1/AC2). A refresh that failed, a
// seq the model cannot read, a board that has moved past the memo's cursor, and
// a run the model does not carry all answer the fold the memo replaced — the
// fail-closed arm SPEC-062 MUST names.
func (c *Chief) haltModelRows(ctx context.Context) ([]HaltReport, error) {
	if err := c.refreshBoard(ctx); err != nil {
		return c.haltRowsFull(ctx)
	}
	seq, seqOK := c.journalSeqNow(ctx)
	c.rm.mu.Lock()
	memo := c.rm.halts
	c.rm.mu.Unlock()
	// Both keys must stand: the seq the fold was proved against, and the board
	// cursor the fold came off. A row an outside process appended after this
	// refresh read moves the cursor under the memo's, and the memo's rows are
	// the board's older answer — the memo is dropped and the fold re-runs.
	if memo != nil && seqOK && memo.seq == seq && memo.cursor == c.boardCursor() {
		return memo.rows, nil
	}
	rows, cursor, ok := c.foldHaltRows()
	if !ok {
		// A run the model does not carry: the board-cached fold, the read the
		// memo replaced, whose own fallback is the per-run replay.
		return c.haltRows(ctx)
	}
	if seqOK {
		c.rm.mu.Lock()
		c.rm.halts = &haltMemo{seq: seq, cursor: cursor, rows: rows}
		c.rm.mu.Unlock()
	}
	return rows, nil
}

// boardCursor is the seq the board cache's fold reached — the cursor a halt
// fold read. It is the memo's freshness key beside the journal seq (SPEC-062
// ### CDT-897 AC2).
func (c *Chief) boardCursor() int64 {
	bc := &c.board
	bc.mu.Lock()
	defer bc.mu.Unlock()
	return bc.cursor
}

// foldHaltRows folds every run's halt rows off the board cache, in (run id,
// seq) order — the fold `haltRows` does over the cached replays, run over the
// cache's own order under one lock. A run the cache lists but does not carry
// answers false, and the caller takes the fold the cache replaced. The cursor
// is the cache's own, read in the same lock as the rows: the pair is the memo's
// key.
func (c *Chief) foldHaltRows() ([]HaltReport, int64, bool) {
	bc := &c.board
	bc.mu.Lock()
	var out []HaltReport
	for _, id := range bc.order {
		e, ok := bc.entries[id]
		if !ok || e.st == nil {
			bc.mu.Unlock()
			return nil, 0, false
		}
		out = appendHaltReports(out, id, e.st.Halts)
	}
	cursor := bc.cursor
	bc.mu.Unlock()
	sortHaltReports(out)
	return out, cursor, true
}

// liveOverlay raises a replayed state's liveness stamps to the in-memory
// readings the run's resident supervisor publishes (SPEC-062 AC3): the run's
// last-output time and its last beat, refreshed on every poll and beat tick.
//
// The journal's rows for these readings are coalesced (SPEC-062 AC3), so the
// journaled stamp lags the reading by up to one coalescing window. Every reading
// the board takes — the quiet reading, the no-progress flag, the CDT-888
// failed-correction clearing, and the watchdog's stall verdict — judges the live
// stamp, so it fires at the instant it fired before the rows were coalesced.
//
// A run this process does not supervise, a supervisor that stopped publishing,
// and a stamp the window has passed all answer the state unchanged: the journal
// is the whole reading for a run no one is watching.
func (c *Chief) liveOverlay(st *journal.State) *journal.State {
	if st == nil || st.RunID == "" {
		return st
	}
	s, ok := agent.LiveStampsAt(st.RunID, c.now())
	if !ok {
		return st
	}
	return st.WithLiveness(s.HeartbeatTS, s.ProgressTS)
}

// cachedDetail answers one run's cached detail readings — the host the start
// record names and the host session id — and whether the model carries the run
// at all. A false is a run this serve never folded: the caller reads the run's
// rows, the smaller walk the reader took before the model existed (SPEC-062
// AC4's fail-closed shape).
func (c *Chief) cachedDetail(runID string) (detailState, bool) {
	e, ok := c.boardSnapshot(runID)
	if !ok {
		return detailState{}, false
	}
	return e.detail, true
}

// modelState answers one run's replayed state from the read model, rolled
// forward to the journal's tail, and whether the model carries the run. The
// background passes read the model through this seam (SPEC-062 ### CDT-897
// AC3): a pass over an unchanged journal folds nothing and decodes no row,
// because the model already holds the state the replay projects. A false is
// fail-closed — a refresh that failed, a run the model never folded, or a
// state it cannot name — and the caller falls back to the engine's own replay.
func (c *Chief) modelState(ctx context.Context, runID string) (*journal.State, bool) {
	if runID == "" {
		return nil, false
	}
	if err := c.refreshBoard(ctx); err != nil {
		return nil, false
	}
	e, ok := c.boardSnapshot(runID)
	if !ok || e.st == nil || e.st.RunID == "" {
		return nil, false
	}
	return e.st, true
}

// runState answers one run's replayed state through the model, with the
// engine's own per-run replay as the fail-closed fallback. The background
// passes take it (SPEC-062 ### CDT-897 AC3): the answer is the same state, the
// model carries it at no read, and the replay runs only where the model
// declined. The state is the model's own snapshot — read it, never mutate it.
func (c *Chief) runState(ctx context.Context, runID string) (*journal.State, error) {
	if st, ok := c.modelState(ctx, runID); ok {
		if st.ReplayFailed {
			return st, journal.ErrReplayInconsistent
		}
		return st, nil
	}
	return c.eng.RunState(ctx, runID)
}

// stateOf answers one run's replayed state with the live liveness stamps
// overlaid, and nil for a run the journal carries no readable rows for — an
// unknown id, junk, and a refused replay all answer nil. It is the passes'
// shared reading seam: the model first, the engine's replay as the fallback.
func (c *Chief) stateOf(ctx context.Context, runID string) *journal.State {
	if runID == "" {
		return nil
	}
	st, err := c.runState(ctx, runID)
	if err != nil {
		return nil
	}
	return c.liveOverlay(st)
}
