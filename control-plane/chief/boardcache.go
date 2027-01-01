package chief

import (
	"context"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
)

// The derived board cache (SPEC-044 ### CDT-822 AC7). The board fold decodes
// the whole journal once per row and once more for the run ids — three full
// decodes of a 53,192-event journal per GET /v1/runs. The cache holds, per
// run, the state the replay projects and the readings the board folds, and
// rolls them forward on every serve through the journal engine's read-side
// cursor (EventsAfter) and mid-replay snapshot (ReplayFrom): only the rows
// appended since the last serve decode. No journal row is added, deleted, or
// rewritten (ADR 0001), and the readings' answers do not move — the cache
// moves only their cost.

// boardEntry is one run's derived board state: the replayed state snapshot,
// the live-work seq pair, and the detail readings the board row and the run
// detail view both fold. The state pointer is immutable once stored — a
// forward fold replays onto it through ReplayFrom, which clones — so a
// reader that copied the entry reads a consistent snapshot.
type boardEntry struct {
	st           *journal.State
	completedSeq int64
	detail       detailState
	caps         capsState
	// lifecycle is the run's lifecycle rows in seq order — the rows the Today
	// digest's day counts fold (SPEC-056 ### CDT-872 AC2). The fold that already
	// decodes every row appends them, so the served set costs no second decode.
	lifecycle []LifecycleRow
}

// fold rolls the entry's last-wins readings forward over rows in seq order —
// the same per-event rules the full scan applies, so folding the tail
// reproduces the full scan exactly.
func (e *boardEntry) fold(evs []journal.Event) {
	for _, ev := range evs {
		e.detail.applyDetail(ev)
		e.caps.applyCaps(ev)
		if lifecycleKinds[ev.Kind] {
			e.lifecycle = append(e.lifecycle, LifecycleRow{Kind: string(ev.Kind), TS: ev.TS})
		}
		if ev.Kind == journal.KindRunCompleted {
			e.completedSeq = ev.Seq
		}
	}
	if len(e.lifecycle) > lifecycleBound {
		e.lifecycle = e.lifecycle[len(e.lifecycle)-lifecycleBound:]
	}
}

// newBoardEntry replays one run's rows and folds its derived readings —
// the cold path a fresh cache and a run the cache has not seen both take.
func newBoardEntry(evs []journal.Event) (*boardEntry, error) {
	st, err := journal.Replay(evs)
	if err != nil {
		// One inconsistent run is a raw row, not a failed whole board.
		st, _ = journal.ReplayRaw(evs)
	}
	if st == nil {
		return nil, err
	}
	e := &boardEntry{st: st}
	e.fold(evs)
	return e, nil
}

// boardCache is the board's derived state. Guarded by mu: a refresh and a
// snapshot copy never interleave.
type boardCache struct {
	mu      sync.Mutex
	cursor  int64
	order   []string
	entries map[string]*boardEntry
}

// resetLocked drops every cached answer. A failed refresh and a regressed
// seq both take it, so the next serve rebuilds from the journal — the
// fail-closed fallback the full read answers.
func (bc *boardCache) resetLocked() {
	bc.cursor = 0
	bc.order = nil
	bc.entries = nil
}

// boardMaxSeq reads the journal's current seq high-water mark through the
// journal's own helper — the cheap check that an unchanged journal costs
// (journal.MaxSeq).
func (c *Chief) boardMaxSeq(ctx context.Context) (int64, error) {
	if c.boardMaxSeqFn != nil {
		return c.boardMaxSeqFn(ctx)
	}
	return journal.MaxSeq(ctx, c.eng)
}

// refreshBoard rolls the board cache forward to the journal's tail. The rows
// appended since the last serve are the whole read, so a halt or a
// completion appended after one board read stands in the next one — the
// freshness bound is one poll. Every failure resets the cache, so the
// caller's fallback is the full read the cache replaced — the cache never
// widens or delays an answer.
func (c *Chief) refreshBoard(ctx context.Context) error {
	bc := &c.board
	bc.mu.Lock()
	defer bc.mu.Unlock()

	max, err := c.boardMaxSeq(ctx)
	if err != nil {
		bc.resetLocked()
		return err
	}
	// The journal's high-water moves the read model with it: a ledger card's
	// provenance verdict is proved against this seq, and a regressed one is a
	// journal that no longer exists (SPEC-062 AC4).
	c.noteJournalSeq(max)
	if bc.cursor > max {
		// A regressed seq is a fresh journal under the same engine: the
		// cached states answer a journal that no longer exists.
		bc.resetLocked()
	}
	if bc.cursor == max {
		return nil
	}
	if bc.entries == nil {
		// A cold model asks the snapshot store first (SPEC-062 AC5): a run the
		// journal closed and the store covers at its newest seq is served with
		// no read of its rows. Every run the store does not cover folds from its
		// own rows, and no other run's rows decode. A build that could not read
		// the listing leaves the cache empty and this take the tail read below.
		if c.buildFromSnapshots(ctx, bc, max) {
			return nil
		}
		bc.entries = map[string]*boardEntry{}
	}
	evs, err := c.eng.EventsAfter(ctx, bc.cursor)
	if err != nil {
		bc.resetLocked()
		return err
	}
	// Group the tail by run, keeping the seq order inside each group and the
	// first-appearance order across groups — the order the full read's
	// first-appearance scan answers.
	var (
		groups = map[string][]journal.Event{}
		fresh  []string
		seen   = map[string]bool{}
	)
	for _, ev := range evs {
		if bc.entries[ev.RunID] == nil && !seen[ev.RunID] {
			seen[ev.RunID] = true
			fresh = append(fresh, ev.RunID)
		}
		groups[ev.RunID] = append(groups[ev.RunID], ev)
	}
	for _, runID := range fresh {
		bc.order = append(bc.order, runID)
	}
	freshSet := map[string]bool{}
	for _, runID := range fresh {
		freshSet[runID] = true
		e, err := newBoardEntry(groups[runID])
		if err != nil {
			bc.resetLocked()
			return err
		}
		bc.entries[runID] = e
	}
	for runID, tail := range groups {
		if freshSet[runID] {
			continue
		}
		e := bc.entries[runID]
		st, err := journal.ReplayFrom(e.st, tail)
		if err != nil {
			st, _ = journal.ReplayRawFrom(e.st, tail)
		}
		if st == nil {
			bc.resetLocked()
			return err
		}
		e.st = st
		e.fold(tail)
	}
	// The cursor is the last folded row's seq: rows appended between the max
	// read and the tail read fold on the next serve, never twice.
	if len(evs) > 0 {
		bc.cursor = evs[len(evs)-1].Seq
	}
	return nil
}

// boardSnapshot copies one run's entry out of the cache under its lock. The
// callers read it in the same serve that refreshed the cache — Runs and Run
// refresh first — so a false here is a run the journal carries no rows for,
// or a serve on the fail-closed path.
func (c *Chief) boardSnapshot(runID string) (boardEntry, bool) {
	bc := &c.board
	bc.mu.Lock()
	defer bc.mu.Unlock()
	e, ok := bc.entries[runID]
	if !ok {
		return boardEntry{}, false
	}
	return *e, true
}

// boardIDs lists the run ids the cache carries, in first-appearance order —
// the order the full read answers.
func (c *Chief) boardIDs() []string {
	bc := &c.board
	bc.mu.Lock()
	defer bc.mu.Unlock()
	ids := make([]string, len(bc.order))
	copy(ids, bc.order)
	return ids
}

// boardRuns serves the board rows from the cache and folds the live-work
// rules over the served set at serve time — the same fold the full read
// runs, so one row per ticket and one needs-operator reading reach every
// reader (CDT-788 R1–R5). A refresh that failed answers with the full read.
// The acknowledgment record is read once for the whole read (SPEC-045
// ### CDT-888 AC4), so one board poll costs it one file read.
func (c *Chief) boardRuns(ctx context.Context) ([]RunStatus, error) {
	acked := c.ackedKeysMemoized()
	if err := c.refreshBoard(ctx); err != nil {
		return c.runsFull(ctx, acked)
	}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		return c.runsFull(ctx, acked)
	}
	ids := c.boardIDs()
	now := c.now()
	out := make([]RunStatus, 0, len(ids))
	for _, id := range ids {
		e, ok := c.boardSnapshot(id)
		if !ok {
			return c.runsFull(ctx, acked)
		}
		out = append(out, c.boardRow(ctx, e, slots, now, backfillOn, acked))
	}
	// The closed runs are finished: store their final rows so a later cold model
	// serves them without a replay (SPEC-062 AC5). A write that fails leaves the
	// run on its rows and a later serve tries again.
	c.compactTerminal()
	c.foldLiveWork(out, now)
	return out, nil
}

// boardRow builds one board row from a cache entry and the serve-time
// readings: the quiet reading, the shipped reading, the phase (the entry's
// replay plus the ticket's ledger set, SPEC-044 ### CDT-816), and the queue
// state all still read at serve time over the served set (AC7). The fill flag
// is the title backfill's write permission (titleBackfill), and acked is the
// read's acknowledgment set, read once for the read (SPEC-045 ### CDT-888 AC4).
func (c *Chief) boardRow(ctx context.Context, e boardEntry, slots []queue.Slot,
	now time.Time, fill titleBackfill, acked ackSet) RunStatus {
	// The liveness stamps of a run this process supervises are the in-memory
	// ones, refreshed on every poll and beat tick (SPEC-062 AC3): the journal's
	// coalesced rows lag them by up to one cadence, and every reading below —
	// the quiet reading, the progress stamps the failed-correction predicate
	// compares, and the recovery-ladder readings — judges the live pair so no
	// reading's instant moves.
	st := c.liveOverlay(e.st)
	slot, slotHost := slotState(slots, st.RunID)
	// The phase reading (SPEC-044 ### CDT-816) rides the same cached
	// replay the row is built off, so the cache and the full-read
	// fallback answer identically. The stamp it names is the run's phase-change
	// progress reading (SPEC-045 ### CDT-888 AC2) — the same walk, so the card
	// that clears a reading is the card the phase reads.
	phase, cardTS := c.currentPhase(ctx, e)
	rs := RunStatus{
		RunID: st.RunID, State: st.Name(), Ticket: st.Ticket, Workflow: st.Workflow,
		Model: st.Model, Owner: st.Owner, Stint: st.Stint,
		LastHeartbeatTS: st.HeartbeatTS,
		Slot:            slot,
		SlotHost:        slotHost,
		Phase:           phase,
		QueuePosition:   queuePosition(slots, st.RunID),
		RunnerType:      c.runnerType(),
	}
	// The live-work fold's readings (CDT-788 AC1), carried off the cached
	// replay: the halt row's seq, the completed row's seq, and the
	// watchdog's quiet reading at serve time. The progress stamps the
	// failed-correction predicate compares ride the same replay (CDT-888 AC2).
	rs.status, rs.newestTS = st.Status, st.LastTS
	rs.haltSeq, rs.completedSeq = haltSeqOf(st), e.completedSeq
	rs.quietNow = quietReading(st, now)
	rs.progressTS, rs.attemptTS, rs.cardTS = st.ProgressTS, st.AttemptTS, cardTS
	// The shipped reading (SPEC-044 ### CDT-812 AC3) rides the serve-time
	// fold as before: the ship card and the master commit are read now, so a
	// release that lands between two polls reads Shipped on the next one.
	rs.shippedNow = c.shippedAttemptReading(ctx, st)
	// The version the release commit names, and the day it landed, ride the same
	// cached master log (SPEC-056 ### CDT-872 AC2): the Today digest's ship row
	// prints both, and an unshipped row never asks for them.
	if rs.shippedNow {
		rel := c.masterReleaseForTicket(st.Ticket)
		rs.ShippedVersion, rs.ShippedTS = rel.Version, rel.TS
	}
	// The lifecycle rows the Today digest counts (SPEC-056 ### CDT-872 AC2) come
	// off the cached fold, so both board reads serve the same set.
	rs.Lifecycle = e.lifecycle
	// The board row carries the host and the title (CDT-763-C4) off the
	// cached detail fold — the same fold the detail page reads.
	rs.Host, rs.Title = string(e.detail.host), e.detail.title
	c.finishStatus(ctx, &rs, st, slot, slotHost, fill, acked)
	return rs
}

// shippedAttemptReading is the serve-time ship signal shared by the board and
// the recovery-ladder carrier fold. The journal row remains an operator halt.
func (c *Chief) shippedAttemptReading(ctx context.Context, st *journal.State) bool {
	return st != nil && st.Status == journal.StatusHalted && st.Ticket != "" &&
		c.shipCardForTicket(ctx, st.Ticket, c.seedCardLinks(ctx, st)) &&
		c.masterCommitForTicket(st.Ticket)
}

// finishStatus fills the serve-time tail every status row shares: the title
// backfill, the host fallbacks, and the halt report. The fill flag is the title
// backfill's write permission (titleBackfill): the row reads the title either
// way, and a read that stands in front of a refusal writes no row. acked is the
// read's acknowledgment set, read once for the read (SPEC-045 ### CDT-888 AC4).
func (c *Chief) finishStatus(ctx context.Context, rs *RunStatus, st *journal.State,
	slot, slotHost string, fill titleBackfill, acked ackSet) {
	// The correction queue (SPEC-044 ### CDT-828 AC2) rides the same replayed
	// state the row is built off, so every reader — the board, one run, the
	// detail, and the full-read fallback — answers the same states.
	rs.Corrections = correctionReports(st, acked, rs.progressTS, rs.attemptTS, rs.cardTS)
	// The card-provenance violations (SPEC-044 ### CDT-854 AC3) ride the same
	// replay the row is built off, so every reader — the board, one run, the
	// detail, and the full-read fallback — names the refused cards the way the
	// journal recorded them.
	rs.CardViolations = c.servedViolations(st)
	// The recovery-ladder readings (SPEC-044 ### CDT-860 AC1, AC6) ride the same
	// replayed state the row is built off: the journaled step rows, the open
	// operator question with the durable-progress clearing rule, and the
	// waiting_model reading. The board, one run, the detail, and the full-read
	// fallback therefore answer one ladder reading.
	rs.Recovery, rs.OperatorQuestion, rs.questionTS, rs.WaitingModel =
		recoveryReadings(st, rs.progressTS, rs.attemptTS, rs.cardTS)
	// The post-release episode readings (SPEC-063 ### CDT-861 AC8): the release
	// the episode watches, the tickets its subject names, its journaled steps,
	// and the open question. The episode row is its own row — the run id the
	// journal gives it carries no ticket and no attempt suffix, so the
	// live-work fold never folds it into the release ticket's attempt group —
	// and its needs_operator signal is its own question, served here so the
	// board, one run, the detail, and the full-read fallback answer one reading.
	rs.Release = releaseEpisodeOf(st)
	if rs.Release != nil && rs.Release.Question != "" && !rs.Release.Superseded {
		rs.OperatorQuestion = rs.Release.Question
		rs.releaseOpen = true
	}
	if rs.Title == "" && st.Ticket != "" {
		// The backfill (SPEC-045 ### CDT-789 AC1): a run the journal leaves
		// untitled whose ticket resolves to a titled item gains its one
		// ticket.title row here, once, and the served row reads the store's
		// H1 from this serve onward.
		rs.Title = c.backfillTitle(ctx, st, rs.RunID, fill)
	}
	// A run that waits for a spawn slot has no start row yet, so the
	// refused grant's host stands in.
	if rs.Host == "" && slot == queue.SlotWaiting {
		rs.Host = slotHost
	}
	if rs.Host == "" {
		// The journal names no host command (a native runner's seam spawns
		// no host CLI): the chief's own record of the routed start names
		// the host — the same reading Correct resolves first (CDT-763-C4).
		c.mu.Lock()
		rec, ok := c.runs[rs.RunID]
		c.mu.Unlock()
		if ok && rec.Host != "" {
			rs.Host = string(rec.Host)
		}
	}
	if st.Halt != nil {
		h := haltReport(rs.RunID, *st.Halt)
		rs.Halt = &h
	}
	if st.Suspend != nil {
		// The parked row's own record (SPEC-054 AC1, AC4): the park's stamp,
		// the force flag, and every item the unload ended. The value copy keeps
		// the served row independent of the cached replay.
		su := *st.Suspend
		rs.Suspend = &su
	}
}
