package chief

import (
	"context"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The phase ladder (SPEC-044 ### CDT-816 AC1): the words the Chief UI's stage
// bar reads (SPEC-045 ### CDT-813 AC1 — cmd/chiefd/web/app.js PHASE_STAGES maps
// them onto the six segments). The page consumes the word unchanged; review
// and qa are on the bar but this reading never serves them (AC2).
const (
	phaseClaim     = "claim"
	phasePlan      = "plan"
	phaseImplement = "implement"
	phaseShip      = "ship"
	phaseWrap      = "wrap"
)

// phaseForCard is AC2's one fixed mapping: the rung one mapped decision card
// places the run on, and whether the mapping names the card at all. A card the
// mapping does not name — a reroute-epic, a merge at plan-approve, a gate
// outside the three — is no card, and the reading stays on the rung the
// previous mapped card set.
//
// The clean-pass word rides both spellings: skills/autopilot/self-answer.md M4
// § e answers a clean gate scope-confirm → proceed, plan-approve → approve,
// ship-choice → pr, so `approve` is the plan-approve verdict the live ledgers
// carry most (259 approve against 44 proceed on the live record), and a mapping
// that named only `proceed` would park every autopilot run at plan.
func phaseForCard(gate, decision string) (string, bool) {
	switch gate {
	case cardGateScopeConfirm:
		switch decision {
		case cardDecisionHalt, cardDecisionRework:
			return phaseClaim, true
		case cardDecisionProceed, cardDecisionApprove:
			return phasePlan, true
		}
	case cardGatePlanApprove:
		switch decision {
		case cardDecisionHalt, cardDecisionRework:
			return phasePlan, true
		case cardDecisionProceed, cardDecisionApprove:
			return phaseImplement, true
		}
	case cardGateShipChoice:
		switch decision {
		case cardDecisionHalt, cardDecisionProceed, cardDecisionApprove, cardDecisionPR:
			return phaseShip, true
		case cardDecisionRework:
			return phaseImplement, true
		case cardDecisionMerge:
			return phaseWrap, true
		}
	}
	return "", false
}

// ledgerPhase folds the ticket's decision-card ledger set onto the ladder and
// answers the rung its last mapped card names (AC2). The set is the ticket's
// own ledger plus every nested child ledger beside it, and it is the ticket's
// history, so no attempt boundary bounds it: the same scope the ship card
// takes. The walk, the skip rules, and the cost law are foldLedgerCards'
// (ship.go) — this reading's half is the per-card rule below, and no card stops
// the walk because the fold wants the whole set. A run whose ticket is empty
// answers no card: cardLedgerPaths refuses the empty id.
//
// The set merges by stamp: the newer stamp wins and an equal stamp advances,
// because the ledger is append-only (SPEC-033 M13) so a card read later of a
// set read in one pass is the later verdict.
//
// The second answer is the stamp of the card that won — the newest mapped stamp
// the fold accepts. It is the phase-change progress reading the failed-
// correction predicate rides (SPEC-045 ### CDT-888 AC2), and it comes from the
// same walk on purpose: the card that clears a reading is the card the phase
// reads, so the two never disagree.
func (c *Chief) ledgerPhase(ctx context.Context, ticket string,
	links *cardLinks) (phase, stamp string) {
	bestTS, have := "", false
	c.foldLedgerCards(ctx, ticket, links, func(card decisionCard) bool {
		p, ok := phaseForCard(card.Gate, card.Decision)
		if ok && (!have || cardMovesOn(bestTS, card.TS)) {
			phase, bestTS, have = p, card.TS, true
		}
		return false
	})
	return phase, bestTS
}

// cardMovesOn reports whether a card read later of the ledger set wins over the
// best the reading has: the newer stamp wins and an equal stamp advances. A
// stamp that does not parse on either side cannot order the cards, so the best
// stands — the conservative, fail-closed arm: a first mapped card stamped
// unparseably freezes the reading against every later parseable card, and the
// phase keeps the earliest rung the set proved rather than guessing a later one
// from a stamp the reading cannot read.
func cardMovesOn(bestTS, cardTS string) bool {
	best, errBest := journal.ParseTS(bestTS)
	next, errCard := journal.ParseTS(cardTS)
	if errBest != nil || errCard != nil {
		return false
	}
	return !next.Before(best)
}

// currentPhase derives the phase the board serves for one run (SPEC-044
// ### CDT-816 AC1): a serve-time fold of the replayed journal state and the
// ticket's decision-card ledger set onto the phase ladder — the CDT-788 shape,
// over the durable records the run already writes. The journal's claim row
// gives the claim rung and a run_completed row the wrap rung; the ledger's last
// mapped card sets the rung in between (AC2).
//
// The C3 phase-event spool this field used to fold has no writer — the spool is
// empty on the live record, so every served row answered null (CDT-816's
// premise, 57 of 57). The spool package and its contract stay untouched: the
// served phase stops reading it, and the run writes no new record for it (no
// new journal event kind, no spool write, no orchestrate-skill change).
//
// The reading fails closed (AC3): a run the journal carries no rows for, and
// one whose rows carry no claim with no mapped card in its ledger set, serves
// no phase, and the page keeps its neutral grey trail. The numeric stage field
// stays unset on live rows (AC2) — the fixture lane's recorded fill is
// conformance-only.
//
// The board cache entry is the only input, so the cached row and the full-read
// fallback answer identically by construction (AC4, ### CDT-822 AC7).
//
// The second answer is the newest mapped card stamp the fold accepted — the
// phase-change progress reading (SPEC-045 ### CDT-888 AC2). It is the card's own
// stamp even on the row whose rung the completed row sets last: the reading
// names the newest mapped card the set carries, and the wrap rung is the journal
// row's, not the ledger's.
func (c *Chief) currentPhase(ctx context.Context, e boardEntry) (phase, cardTS string) {
	st := e.st
	if st == nil {
		return "", ""
	}
	if st.Status != journal.StatusNew {
		phase = phaseClaim
	}
	// The provenance cache is seeded with the run's own cached replay
	// (SPEC-044 ### CDT-854 AC1/AC3): the cards this run wrote read the link the
	// row's own replay already carries, so a phase fold costs no extra journal
	// decode (the ### CDT-822 AC2 cost law).
	if p, ts := c.ledgerPhase(ctx, st.Ticket, c.seedCardLinks(ctx, st)); p != "" {
		phase, cardTS = p, ts
	}
	if e.completedSeq > 0 {
		phase = phaseWrap
	}
	return phase, cardTS
}

// runnerType resolves the node's runner selection through the C4 loader —
// agent.Load, the node config's single reader — so the board names the
// runner every run on this node rides (AC2). A node with no selection runs
// nothing; the board reports an empty runner type, never a guess.
func (c *Chief) runnerType() string {
	c.runnerOnce.Do(func() {
		cfg, err := agent.Load(nil, nil)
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
// event set stays closed (ADR 0001). The page folds the served fields and
// carries no copy of these rules.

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

// haltSeqOf is the halt-seq half of the live-work seq pair: the seq of the
// halt the run sits in.
func haltSeqOf(st *journal.State) int64 {
	if st.Halt != nil {
		return st.Halt.Seq
	}
	return 0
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
	if _, _, stalled := st.StallReading(now); stalled {
		return true
	}
	return st.ProgressLimitS > 0 && st.ProgressTS != "" &&
		st.SinceProgress(now) > time.Duration(st.ProgressLimitS)*time.Second
}

// liveWorkFamilyWinner selects the board's carrier, or the newest attempt when
// no carrier exists. Both the served fold and the recovery-ladder skip use this
// one ordering so they cannot name different superseders.
func liveWorkFamilyWinner(runs []RunStatus, now time.Time) int {
	if len(runs) == 0 {
		return -1
	}
	newest := 0
	carrier := -1
	for i := range runs {
		if liveWorkNewer(runs[i], runs[newest]) {
			newest = i
		}
		if liveWorkCarriesTicket(runs[i], now) &&
			(carrier < 0 || liveWorkNewer(runs[i], runs[carrier])) {
			carrier = i
		}
	}
	if carrier >= 0 {
		return carrier
	}
	return newest
}

// foldLiveWork derives the served fields for every row (AC1). Rows
// group by ticket; the newest live-or-result attempt of a group is the row that
// carries the ticket (R1, amended by CDT-956), a later run_completed resolves
// the halts it follows (R2), a halt older than archiveAge archives (R4), and
// needs_operator is what is left of the halts and the quiet runs after all
// three (R3, R5). The fold is in place: it sets flags, it never drops a row,
// and it rewrites no journal row — the shipped flag CDT-812 AC3 serves rides
// the ship card and the master commit the same way, so a stopped run on a
// ticket that shipped says shipped to the page while its run_halted row stands
// untouched.
func (c *Chief) foldLiveWork(runs []RunStatus, now time.Time) {
	groups := map[string][]int{}
	for i := range runs {
		key := liveWorkKey(runs[i])
		groups[key] = append(groups[key], i)
	}
	for _, idx := range groups {
		family := make([]RunStatus, len(idx))
		for j, i := range idx {
			family[j] = runs[i]
		}
		newest := idx[liveWorkFamilyWinner(family, now)]
		for _, i := range idx {
			rs := &runs[i]
			if i == newest {
				rs.SupersededBy = ""
			} else {
				rs.SupersededBy = runs[newest].RunID
			}
			if rs.status == journal.StatusHalted && rs.haltSeq > 0 {
				rs.ResolvedBy = liveWorkResolver(runs, idx, rs)
			}
			rs.Archived = liveWorkArchived(*rs, now)
			// The shipped stop (SPEC-044 CDT-812 AC3): the halt the operator
			// chose on a ticket that carries the ship card and the master fold.
			// The journal row stays
			// run_halted with reason operator_halt — the fold ships a reading,
			// it never rewrites the record — and the page words the row Shipped
			// beside the Completed icon off this flag.
			rs.Shipped = rs.shippedNow && rs.Halt != nil &&
				rs.Halt.Reason == run.ReasonOperatorHalt
			rs.NeedsOperator = liveWorkNeeds(*rs) &&
				rs.SupersededBy == "" && rs.ResolvedBy == "" && !rs.Archived
		}
	}
}

// carrierAttempt is the CDT-956 carrier rule, shared by the board fold and the
// recovery-ladder skip. A stopped operator stop, failure, or archived halt does
// not carry a ticket over a live or result-bearing attempt.
func carrierAttempt(rs RunStatus, now time.Time) bool {
	if rs.status == journal.StatusCompleted || rs.shippedNow {
		return true
	}
	switch rs.status {
	case journal.StatusClaimed, journal.StatusRunning, journal.StatusSuspended:
		return true
	case journal.StatusHalted:
		return liveWorkUnchosenHalt(rs) && !liveWorkArchived(rs, now)
	default:
		return false
	}
}

// liveWorkCarriesTicket reports whether an attempt can carry its ticket under
// the amended R1: a live attempt, an unarchived halt the operator did not
// choose, or an attempt that ended with a result. The existing newest-attempt
// order remains the fallback when no attempt qualifies.
func liveWorkCarriesTicket(rs RunStatus, now time.Time) bool {
	return carrierAttempt(rs, now)
}

// liveWorkArchived reports whether a halted attempt is beyond the archive bound.
func liveWorkArchived(rs RunStatus, now time.Time) bool {
	return rs.status == journal.StatusHalted &&
		journalOlderThan(rs.newestTS, now, archiveAge)
}

// liveWorkUnchosenHalt reports whether a halt still asks the operator, rather
// than the operator's own stop. A missing halt report is not a live halt.
func liveWorkUnchosenHalt(rs RunStatus) bool {
	return rs.Halt != nil && rs.Halt.Reason != run.ReasonOperatorHalt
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
// SPEC-044 ### CDT-812 AC3: the halt on a ticket that shipped — the ship card
// and the master commit — is shipped work, so it joins the R2/R4 Done-side fold
// and asks nothing.
func liveWorkNeeds(rs RunStatus) bool {
	// The post-release episode's own question (SPEC-063 ### CDT-861 AC8): the
	// episode row is no halt and no quiet run — its state is the pass's own
	// record — so the open question is the reading that asks the operator, and
	// it stands off the episode row alone, never folded into the release
	// ticket's attempt group.
	if rs.releaseOpen {
		return true
	}
	switch rs.status {
	case journal.StatusHalted:
		return liveWorkUnchosenHalt(rs) && !rs.shippedNow
	case journal.StatusRunning:
		// A failed correction on a live run pages the operator (SPEC-057
		// CDT-855-C1 AC7) while it stands open (SPEC-045 ### CDT-888 AC2): the
		// closed agent.steer outcome is the reading, no new halt reason or event
		// kind. A ladder question on a live run pages them the same way
		// (SPEC-044 ### CDT-860 AC2, SCOPE-Q-3): the served reading is the fold
		// of the question row, cleared only by durable progress newer than that
		// row's stamp — a heartbeat never feeds it.
		return rs.quietNow || failedCorrectionOpen(rs) || rs.questionTS != ""
	default:
		return false
	}
}

// failedCorrectionOpen reports whether one of a run's failed corrections still
// asks the operator (SPEC-045 ### CDT-888 AC2). The reading is the served
// `open` flag the projection computes, so the served flag, `needs_operator`, and
// the page agree by construction — the page re-derives nothing.
//
// Terminal rows never reach the reading: liveWorkNeeds asks it for running runs
// alone.
func failedCorrectionOpen(rs RunStatus) bool {
	for _, c := range rs.Corrections {
		if c.Open {
			return true
		}
	}
	return false
}

// progressMovesOn reports whether one of a run's durable progress readings places
// it strictly after one correction's failure stamp (SPEC-045 ### CDT-888 AC2,
// SCOPE-Q-3): the last session output time, the attempt boundary, and the newest
// mapped decision-card stamp the served phase fold accepts. A heartbeat is no
// progress reading and never reaches this comparison.
//
// The comparison is strictly after: a stamp in the failure's own second keeps
// paging. A stamp the reading cannot parse — the failure's own, or a progress
// record's — answers no movement, so an absent or unreadable stamp never clears
// the reading: the fail-closed arm keeps the operator paged.
func progressMovesOn(progressTS, attemptTS, cardTS, at string) bool {
	failed, err := journal.ParseTS(at)
	if err != nil {
		return false
	}
	for _, ts := range [3]string{progressTS, attemptTS, cardTS} {
		next, err := journal.ParseTS(ts)
		if err != nil {
			continue
		}
		if next.After(failed) {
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
