package chief

import (
	"context"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The Today digest's served readings (SPEC-056 ### CDT-872 AC2). The digest page
// is a fold of served rows: the day's counts fold from the run's own lifecycle
// rows, the ship row names the version the release commit subject carries
// (chief.masterReleaseForTicket), and the day's decision cards ride the ticket's
// ledger walk. Nothing here invents a figure: a row the record carries no
// answer for serves no field, and the page prints the named absence.

// LifecycleRow is one lifecycle row of a run, as the board serves it: the kind
// and the journal's own timestamp. The set is the closed lifecycle vocabulary
// (journal.KindRunClaimed … KindRunFailed) — the rows the Today digest counts a
// day of, and no heartbeat, progress, or intent row.
type LifecycleRow struct {
	Kind string `json:"kind"`
	TS   string `json:"ts"`
}

// lifecycleKinds is the closed set the digest counts: a row of any other kind is
// not a lifecycle move and never reaches the served set.
var lifecycleKinds = map[journal.Kind]bool{
	journal.KindRunClaimed:   true,
	journal.KindRunStarted:   true,
	journal.KindRunHalted:    true,
	journal.KindRunResumed:   true,
	journal.KindRunSuspended: true,
	journal.KindRunCompleted: true,
	journal.KindRunFailed:    true,
}

// lifecycleRowsOf folds one run's rows into the served lifecycle set, oldest
// first. The bound is the newest rows' room to grow: a run that outlives the
// bound keeps its newest lifecycle rows, which are the rows a day's count can
// read (the digest counts the served day, and the served day is the tail).
const lifecycleBound = 64

func lifecycleRowsOf(evs []journal.Event) []LifecycleRow {
	var out []LifecycleRow
	for _, ev := range evs {
		if !lifecycleKinds[ev.Kind] {
			continue
		}
		out = append(out, LifecycleRow{Kind: string(ev.Kind), TS: ev.TS})
	}
	if len(out) > lifecycleBound {
		out = out[len(out)-lifecycleBound:]
	}
	return out
}

// digestTodayParam is the runs read's digest gate: the plain board read stays
// byte-for-byte the read it was, and the digest read names what it needs (the
// ### CDT-822 AC2 cost law — a page never pays for a reading it does not print).
const digestTodayParam = "digest"

// digestTodayValue is the only digest the runs read serves.
const digestTodayValue = "today"

// wantsTodayDigest is the gate's reading of one request's query.
func wantsTodayDigest(q interface{ Get(string) string }) bool {
	return q.Get(digestTodayParam) == digestTodayValue
}

// dayStampOf is the day one journal stamp names, in the record's own UTC: the
// ledger writer (skills/autopilot/append-card.sh) and journal.FormatTS both
// write UTC, so the day is the stamp's leading date and no local-time zone ever
// moves a card into today. An unparseable stamp names no day.
func dayStampOf(ts string) string {
	if _, err := journal.ParseTS(ts); err != nil {
		return ""
	}
	return ts[:len("2006-01-02")]
}

// digestDay is the day the digest reads: the Chief's clock, in the record's UTC
// date form.
func digestDay(now time.Time) string {
	return journal.FormatTS(now)[:len("2006-01-02")]
}

// fillTodayDigest folds the day's decision cards onto the rows the digest read
// serves (SPEC-056 ### CDT-872 AC2). The cards are the ticket's ledger set — its
// own ledger plus the nested child ledgers — read through the decisions tab's
// verbatim walk: the digest names what the operator answered, it grants no
// state, so the CDT-854 link law does not filter it. One walk per ticket, memoized
// for the serve: a ticket's attempts read one ledger, not one per row. Every
// failure is no cards (foldLedgerCards' rule) — an absent ledger is an empty
// list, never a refusal.
func (c *Chief) fillTodayDigest(ctx context.Context, rows []RunDetail, now time.Time) {
	day := digestDay(now)
	byTicket := map[string][]DecisionCard{}
	for i := range rows {
		ticket := rows[i].Ticket
		if ticket == "" {
			continue
		}
		cards, seen := byTicket[ticket]
		if !seen {
			cards = c.ledgerCardsOnDay(ctx, ticket, day)
			byTicket[ticket] = cards
		}
		if len(cards) > 0 {
			rows[i].TodayCards = cards
		}
	}
}

// ledgerCardsOnDay is the ticket's ledger walk narrowed to one day: every card
// whose stamp names that day, oldest first, in ledger-set order.
func (c *Chief) ledgerCardsOnDay(ctx context.Context, ticket, day string) []DecisionCard {
	if _, err := c.cardLedgerPaths(ticket); err != nil {
		return nil
	}
	var out []DecisionCard
	c.foldLedgerCards(ctx, ticket, verbatimCardLinks(), func(card decisionCard) bool {
		if day == "" || dayStampOf(card.TS) != day {
			return false
		}
		out = append(out, DecisionCard{
			TS: card.TS, Gate: card.Gate, Decision: card.Decision,
			DecidedBy: card.DecidedBy, BlockingCondition: card.BlockingCondition,
			Rationale: card.Rationale, Actor: card.Actor,
		})
		return false
	})
	return out
}
