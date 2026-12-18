package agent

import (
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The two stamps that make a decision card an operator ruling
// (SPEC-044 ### CDT-854 AC1): `decided_by: "operator"` is the ruling and
// `actor: "claude-opus-driver"` is the driver that carried it. A run that
// writes one is writing its own verdict, which is the CDT-854 defect: the
// CDT-850 run halted on BC7, chiefd journaled the halt, and 26 seconds later
// the run appended `decision: merge, decided_by: operator,
// actor: claude-opus-driver` to its own ledger and shipped past the halt.
const (
	CardDecidedByOperator = "operator"
	CardActorOpusDriver   = "claude-opus-driver"
)

// CardLink is the journaled evidence an operator/actor card stands on
// (SPEC-044 ### CDT-854 AC1): the seqs and stamps of the run's `agent.steer`
// intent rows and of its `run_halted` rows. It is built from the replayed
// journal state alone, so chiefd reads the link from the record the run cannot
// write — never from a file the run controls (AC3).
//
// The zero value carries no rows: on that reading every operator/actor card is
// unlinked, which is the fail-closed answer a read with no journal gets.
type CardLink struct {
	steers map[int64]string // intent-row seq -> its stamp
	halts  []cardHalt       // every run_halted row, oldest first
}

// cardHalt is one `run_halted` row's position: the journal seq and its stamp.
type cardHalt struct {
	seq int64
	ts  string
}

// NewCardLink projects the link law's evidence out of one replayed state. The
// steer rows are the intent rows of the `agent.steer` effect — the row the
// correction verb writes before it injects anything — and the halt rows are
// every halt the run has landed, resumed ones included: a card that follows a
// halt needs a link that follows that same row.
func NewCardLink(st *journal.State) CardLink {
	link := CardLink{}
	if st == nil {
		return link
	}
	for _, e := range st.Effects {
		if e.Effect != EffectSteer {
			continue
		}
		if link.steers == nil {
			link.steers = map[int64]string{}
		}
		link.steers[e.Seq] = e.TS
	}
	for _, h := range st.Halts {
		link.halts = append(link.halts, cardHalt{seq: h.Seq, ts: h.TS})
	}
	return link
}

// CardNeedsLink reports whether one card carries an operator stamp and so needs
// a journaled correction link to stand. The stamp is the card's own text, so a
// run can forge it — that is exactly why the answer here is a demand for the
// journal, never a trust.
func CardNeedsLink(decidedBy, actor string) bool {
	return decidedBy == CardDecidedByOperator ||
		strings.EqualFold(actor, CardActorOpusDriver)
}

// CardStands reports whether one card is worth anything to a chiefd reading
// (SPEC-044 ### CDT-854 AC1). A card with no operator stamp stands as it always
// has. An operator/actor card stands only when all of this holds:
//
//   - it names a `correction_seq` that equals the seq of an `agent.steer`
//     intent row journaled for this run;
//   - that row is journaled at or before the card (its stamp is at or before
//     the card's stamp);
//   - for a card stamped at or after a `run_halted` row, the linked intent row
//     is journaled after that halt row (its seq is above the halt row's seq).
//
// Every unreadable stamp fails the card closed: a reading that cannot order the
// rows cannot prove the link, and the CDT-850 case is a run that gained a ship
// from a card chiefd could not prove. correctionSeq 0 means the card names no
// link (absent key, JSON null, or a value that is not a seq) — for an operator
// card that is a refusal.
func (l CardLink) CardStands(decidedBy, actor, cardTS string, correctionSeq int64) bool {
	if !CardNeedsLink(decidedBy, actor) {
		return true
	}
	if correctionSeq <= 0 {
		return false
	}
	steerTS, ok := l.steers[correctionSeq]
	if !ok {
		return false
	}
	cardAt, err := journal.ParseTS(cardTS)
	if err != nil {
		return false
	}
	steerAt, err := journal.ParseTS(steerTS)
	if err != nil {
		return false
	}
	if steerAt.After(cardAt) {
		return false
	}
	// The halt leg: the newest halt row at or before the card is the one the
	// card follows, and the link must sit after that row in the journal.
	var last *cardHalt
	for i, h := range l.halts {
		at, err := journal.ParseTS(h.ts)
		if err != nil {
			return false
		}
		if cardAt.Before(at) {
			continue
		}
		last = &l.halts[i]
	}
	if last != nil && correctionSeq <= last.seq {
		return false
	}
	return true
}

// CardProvenanceViolation is the named violation of AC3: an operator/actor card
// the journal cannot link. It rides an existing journal kind — the closed set
// has no room for a new one (SPEC-044's closed-set rule) — as a `repair` row
// whose target is this string.
const CardProvenanceViolation = "card_provenance_violation"
