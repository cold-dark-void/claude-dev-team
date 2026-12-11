package chief

import (
	"context"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/spool"
)

// spoolPhases is the default phase-event read: the C3 phase-event spool
// (control-plane/spool) — the phase-event contract that names the lifecycle
// vertex a run occupies. The chief reads it; it never writes it: the
// spool's one writer is the run's lease owner (control-plane/run,
// CDT-642 AC4).
type spoolPhases struct{}

// PhaseEvents reads one run's phase events, in spool order.
func (spoolPhases) PhaseEvents(_ context.Context, runID string) ([]spool.Record, error) {
	sp, err := spool.OpenDefault()
	if err != nil {
		return nil, err
	}
	recs, err := sp.Records()
	if err != nil {
		return nil, err
	}
	var out []spool.Record
	for _, r := range recs {
		if r.RunID == runID {
			out = append(out, r)
		}
	}
	return out, nil
}

// currentPhase folds one run's phase events into the phase the board
// reports (AC2): the phase the run's latest phase event names — the
// lifecycle vertex the run occupies on the /orchestrate ladder. The fold
// fails closed: no phase event, no phase — the state field still says
// where the machine is, and a broken spool never breaks the board.
func (c *Chief) currentPhase(ctx context.Context, runID string) string {
	read := c.phaseEvents
	if read == nil {
		read = spoolPhases{}.PhaseEvents
	}
	recs, err := read(ctx, runID)
	if err != nil {
		return ""
	}
	phase := ""
	for _, r := range recs {
		if p := strings.TrimSpace(r.Phase); p != "" {
			phase = p
		}
	}
	return phase
}

// runnerType resolves the node's runner selection through the C4 loader —
// agent.Load, the node config's single reader — so the board names the
// runner every run on this node rides (AC2). A node with no selection runs
// nothing; the board reports an empty runner type, never a guess.
func (c *Chief) runnerType() string {
	c.runnerOnce.Do(func() {
		cfg, err := agent.Load(nil)
		if err != nil {
			return
		}
		c.runner = string(cfg.Runner)
	})
	return c.runner
}

// queuePosition ranks a run's waiting runner in the queue (AC2): the
// 1-based position among the waiting slots, in ledger order. A run whose
// runner holds its slot — or holds none — queues no one: the position is 0.
func queuePosition(slots []queue.Slot, runID string) int {
	pos := 0
	for _, s := range slots {
		if s.State != queue.SlotWaiting {
			continue
		}
		pos++
		if s.RunID == runID {
			return pos
		}
	}
	return 0
}

// --- The live-work fold (CDT-788 R1–R5, SPEC-045 ### CDT-788) ----------
//
// The rules the board needs are derived here, at serve time, from the
// replayed journal: no journal row is added, deleted, or rewritten, and the
// event set stays closed (ADR 0001). The page folds the four served fields
// and carries no copy of these rules.

// archiveAge is R4's bound (AC5): a halted run whose newest journal event is
// older than this at serve time is archived history. The bound is the
// ticket's, not a tuned reading of the wall clock, and the clock it judges
// against is Chief.Now — injectable, so the test names the day.
const archiveAge = 7 * 24 * time.Hour

// liveWorkKey is the ticket one row belongs to: the ticket the journal
// names, and for a run the journal gives no ticket, its run id with the
// attempt suffix the M2 allocator wrote cut off (the probe fixture's pair is
// the shape that needs the fallback).
func liveWorkKey(rs RunStatus) string {
	if rs.Ticket != "" {
		return rs.Ticket
	}
	i := strings.LastIndex(rs.RunID, attemptSuffix)
	if i > 0 && attemptFromTail(rs.RunID[i+len(attemptSuffix):]) > 0 {
		return rs.RunID[:i]
	}
	return rs.RunID
}

// liveWorkSeqs reads the two seq facts R2 needs off one replay: the seq of
// the halt the run sits in, and the seq of its run_completed row. The seq is
// the journal's global counter (schema.sql: AUTOINCREMENT), so it orders rows
// across runs — the only ordering that answers "later" for R2.
func liveWorkSeqs(events []journal.Event, st *journal.State) (haltSeq, completedSeq int64) {
	if st.Halt != nil {
		haltSeq = st.Halt.Seq
	}
	for _, ev := range events {
		if ev.Kind == journal.KindRunCompleted {
			completedSeq = ev.Seq
		}
	}
	return haltSeq, completedSeq
}

// quietReading is the watchdog's and the progress reading's verdict at serve
// time: the run the journal still calls running whose session went quiet past
// a journaled bound. Checks computes the same two flags for /v1/checks
// (CDT-671); this is the reading the board's needs-operator fold rides
// (CDT-697 AC5, served from CDT-788 AC1), so the page folds one field.
func quietReading(st *journal.State, now time.Time) bool {
	if st.Status != journal.StatusRunning {
		return false
	}
	if st.StallLimitS > 0 && st.SinceHeartbeat(now) > time.Duration(st.StallLimitS)*time.Second {
		return true
	}
	return st.ProgressLimitS > 0 && st.ProgressTS != "" &&
		st.SinceProgress(now) > time.Duration(st.ProgressLimitS)*time.Second
}

// foldLiveWork derives the four served fields for every row (AC1). Rows
// group by ticket; the newest attempt of a group is the row that carries the
// ticket (R1), a later run_completed resolves the halts it follows (R2), a
// halt older than archiveAge archives (R4), and needs_operator is what is
// left of the halts and the quiet runs after all three (R3, R5). The fold is
// in place: it sets flags, it never drops a row.
func (c *Chief) foldLiveWork(runs []RunStatus, now time.Time) {
	groups := map[string][]int{}
	for i := range runs {
		key := liveWorkKey(runs[i])
		groups[key] = append(groups[key], i)
	}
	for _, idx := range groups {
		newest := idx[0]
		for _, i := range idx[1:] {
			if liveWorkNewer(runs[i], runs[newest]) {
				newest = i
			}
		}
		for _, i := range idx {
			rs := &runs[i]
			if i != newest {
				rs.SupersededBy = runs[newest].RunID
			}
			if rs.status == journal.StatusHalted && rs.haltSeq > 0 {
				rs.ResolvedBy = liveWorkResolver(runs, idx, rs)
			}
			rs.Archived = rs.status == journal.StatusHalted &&
				journalOlderThan(rs.newestTS, now, archiveAge)
			rs.NeedsOperator = liveWorkNeeds(*rs) &&
				rs.SupersededBy == "" && rs.ResolvedBy == "" && !rs.Archived
		}
	}
}

// liveWorkNewer picks the ticket's newest row (R1): the highest attempt the
// run id names, with the newest journal event and then the run id breaking a
// tie. The journal's own ts is the tie-break, so a re-spawned attempt ranks
// above the attempt it replaced.
func liveWorkNewer(a, b RunStatus) bool {
	na, nb := attemptFromRunID(a.RunID), attemptFromRunID(b.RunID)
	if na != nb {
		return na > nb
	}
	if a.newestTS != b.newestTS {
		return a.newestTS > b.newestTS
	}
	return a.RunID > b.RunID
}

// liveWorkResolver names the attempt that resolves a halted row (R2): its
// ticket's earliest run_completed row that the journal recorded after the
// halt row. A run_failed is never the resolver — a failed attempt ships
// nothing (Step-5 ruling Q1).
func liveWorkResolver(runs []RunStatus, idx []int, rs *RunStatus) string {
	resolver, best := "", int64(0)
	for _, i := range idx {
		other := runs[i]
		if other.completedSeq <= rs.haltSeq {
			continue
		}
		if resolver == "" || other.completedSeq < best {
			resolver, best = other.RunID, other.completedSeq
		}
	}
	return resolver
}

// liveWorkNeeds is the base needs-operator reading (R3, R5): the halt the
// operator did not choose, and the running run the watchdog reading calls
// quiet. Every other state is history: completed, failed, and a halt the
// operator chose all ask nothing. The halt reading is widened by
// SPEC-045 ### CDT-809 AC2: the halt whose ticket's store item reads closed is
// shipped work, so it joins the R2/R4 Done-side fold and asks nothing.
func liveWorkNeeds(rs RunStatus) bool {
	switch rs.status {
	case journal.StatusHalted:
		return rs.Halt != nil && rs.Halt.Reason != run.ReasonOperatorHalt &&
			!rs.shippedNow
	case journal.StatusRunning:
		return rs.quietNow
	default:
		return false
	}
}

// closedStoreStatuses is AC2's closed set, the spec's words exactly: a status
// line that marks COMPLETED, or the FIXED/CLOSED status in the spellings
// skills/backlog/SKILL.md lists for it. AC2 names this shipped reading and no
// other; the plugin's own terminal classifier
// (skills/backlog/terminal-status.sh) is wider — it counts DONE, CLOSED, and a
// cancelled ticket terminal for pruning — and chiefd does not borrow that
// meaning: a ticket that was cancelled, not shipped, keeps its halt where the
// journal put it.
var closedStoreStatuses = []string{"COMPLETED", "FIXED/CLOSED", "FIXED-CLOSED",
	"FIXED CLOSED"}

// storeItemClosed reads one **Status** line as shipped work (SPEC-045
// ### CDT-809 AC2): the line opens with its status word and the plugin appends
// its closing note to the same line ("COMPLETED (v2.1.24)"), so the match
// reads the word and what follows it. An empty line — no item, an item with no
// status line, a store the process cannot read — answers false: the halt stays
// where the journal puts it.
func storeItemClosed(status string) bool {
	line := strings.ToUpper(strings.TrimSpace(status))
	if line == "" {
		return false
	}
	for _, closed := range closedStoreStatuses {
		if line == closed || strings.HasPrefix(line, closed+" ") ||
			strings.HasPrefix(line, closed+"(") {
			return true
		}
	}
	return false
}

// journalOlderThan reports whether one journal timestamp falls before now by
// more than d. An absent or unreadable time is never old enough: the archive
// fails closed and the row stays where the journal puts it.
func journalOlderThan(ts string, now time.Time, d time.Duration) bool {
	at, err := journal.ParseTS(ts)
	if err != nil {
		return false
	}
	return now.Sub(at) > d
}
