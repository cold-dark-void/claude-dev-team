package chief

import (
	"context"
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
	ack       *ackMemo
	delivered *deliveredMemo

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

// deliveredMemo is the page record's delivered set with the record's state.
type deliveredMemo struct {
	size  int64
	mtime time.Time
	set   map[notifyKey]bool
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
		return
	}
	if c.rm.seqKnown && max == c.rm.journalSeq {
		return
	}
	c.rm.journalSeq = max
	c.rm.seqKnown = true
	c.rm.ledgers = nil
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
// model (SPEC-062 AC4): the record the halt scan appends to, stated once per
// change. A record that cannot be read answers the error the read answers, so
// GET /v1/halts and the scan keep their refusal.
func (c *Chief) deliveredKeysMemoized() (map[notifyKey]bool, error) {
	path, err := c.notifyPath()
	if err != nil {
		return nil, err
	}
	size, mtime, ok := fileState(path)
	if !ok {
		return c.deliveredKeys()
	}
	c.rm.mu.Lock()
	memo := c.rm.delivered
	if memo != nil && memo.size == size && memo.mtime.Equal(mtime) {
		set := memo.set
		c.rm.mu.Unlock()
		return set, nil
	}
	c.rm.mu.Unlock()

	set, err := c.readDeliveredKeys(path)
	if err != nil {
		return nil, err
	}
	c.rm.mu.Lock()
	c.rm.delivered = &deliveredMemo{size: size, mtime: mtime, set: set}
	c.rm.mu.Unlock()
	return set, nil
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
