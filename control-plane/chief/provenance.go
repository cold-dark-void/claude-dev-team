package chief

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// cardQuarantineRelDir is the mirror directory the provenance pass writes to
// (SPEC-044 ### CDT-854 AC3): the refused line lands here and the ledger file it
// came from is never rewritten — M13 names the ledger append-only, so the
// chief's refusal is a copy, never an edit.
const cardQuarantineRelDir = shipCardRelPath + "/quarantine"

// maxCardRunIDLen bounds a card's `run_id` field before it reaches the journal
// as a lookup (SPEC-044 ### CDT-854 AC3 review 5): the field is a run's own
// text, and a lookup of a megabyte-long id is a read the pass never needs.
const maxCardRunIDLen = 128

// CardViolation is one decision card the journal cannot link, served on the run
// row and the run detail (SPEC-044 ### CDT-854 AC3): the card the run wrote as
// its own operator ruling, the file its line was mirrored to, and the journal
// row that names the refusal.
type CardViolation struct {
	// Ticket is the ledger the card was written to.
	Ticket string `json:"ticket"`
	// CardTS is the card's own stamp — the position the link law orders on.
	CardTS string `json:"card_ts,omitempty"`
	// Gate and Decision are the card's answers: the ruling the run wrote for
	// itself (the recorded CDT-850 case names ship-choice / merge).
	Gate     string `json:"gate,omitempty"`
	Decision string `json:"decision,omitempty"`
	// DecidedBy and Actor are the two stamps that demanded the link.
	DecidedBy string `json:"decided_by"`
	Actor     string `json:"actor,omitempty"`
	// CorrectionSeq is the link the card named: 0 when it named none.
	CorrectionSeq int64 `json:"correction_seq,omitempty"`
	// Quarantine is the record-root-relative file the line was mirrored to.
	Quarantine string `json:"quarantine"`
	// Seq and TS are the journal row that names the violation — the
	// `card_provenance_violation` repair row the run's record carries. Both are
	// zero for a violation the journal cannot carry, named by Served.
	Seq int64  `json:"seq"`
	TS  string `json:"ts"`
	// Served names why no journal row carries this refusal
	// (SPEC-044 ### CDT-854 AC3 review 5): "terminal" for a run the journal has
	// closed — its record takes no row, only `slot.release` — and "unlinked" for
	// a card whose `run_id` the plane resolves to no run of this ledger's ticket.
	// The pass serves those from its own scan, so AC3 holds for them with no
	// phantom run row and no error on every tick.
	Served string `json:"served,omitempty"`
}

// violationObservation is the card, as data, inside the violation row's
// Observation field, so a serve names what it refused with no ledger read.
type violationObservation struct {
	Ticket        string `json:"ticket"`
	CardTS        string `json:"card_ts,omitempty"`
	Gate          string `json:"gate,omitempty"`
	Decision      string `json:"decision,omitempty"`
	DecidedBy     string `json:"decided_by"`
	Actor         string `json:"actor,omitempty"`
	CorrectionSeq int64  `json:"correction_seq,omitempty"`
	Quarantine    string `json:"quarantine"`
}

// provPass is one provenance pass's readings (SPEC-044 ### CDT-854 AC3 review 5):
// the runs whose replay the pass read, so a ledger of fifty operator cards costs
// one replay per run rather than one per line, and the refusals the journal
// cannot carry, kept for the serve until the next pass replaces them.
type provPass struct {
	states map[string]*journal.State
	served map[string][]CardViolation
}

func newProvPass() *provPass {
	return &provPass{states: map[string]*journal.State{}, served: map[string][]CardViolation{}}
}

// ScanCardProvenance is the watch's provenance pass (SPEC-044 ### CDT-854 AC3):
// it reads every ticket ledger under the record root and, for every card that
// carries an operator stamp — `decided_by: operator` or
// `actor: claude-opus-driver` — demands the journaled link AC1's law names. A
// card the journal cannot link is refused: its line is mirrored to
// `.claude/autopilot/quarantine/<TICKET>.jsonl`, the ledger keeps its bytes
// untouched, and the run's record carries one `card_provenance_violation` row
// for it — a `repair` row naming that target, because SPEC-044's closed-set rule
// forbids a new event kind.
//
// The row lands only where the journal contract admits one: on a run the plane
// resolves from the ledger (the card's own `run_id`, proven to be a run of that
// ledger's ticket) that the journal has not closed. A closed run takes no row —
// replay admits nothing past terminal but `slot.release` — and an unresolvable
// `run_id` names no run at all, so neither case writes one: the pass keeps that
// refusal in its own serve (CardViolation.Served) so AC3's run row and run
// detail still name it, idempotently, one entry per card per pass.
//
// Every other failure is a smaller pass, never a refusal: a missing ledger
// directory, an unreadable ledger, a corrupt line, and a ticket outside the safe
// shape all answer the way the ledger walkers do — skip. A pass whose mirror
// cannot be written, or whose row is refused by anything but the terminal edge,
// reports the first error and keeps the violations it already proved.
func (c *Chief) ScanCardProvenance(ctx context.Context) ([]CardViolation, error) {
	root, err := c.mroot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, shipCardRelPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			c.setProvServed(nil)
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if !ticketIDRE.MatchString(strings.TrimSuffix(name, ".jsonl")) {
			continue
		}
		names = append(names, name)
	}
	pass := newProvPass()
	var (
		out     []CardViolation
		firstEr error
	)
	for _, name := range names {
		vs, err := c.scanOneLedger(ctx, root, filepath.Join(dir, name), name, pass)
		out = append(out, vs...)
		if err != nil && firstEr == nil {
			firstEr = err
		}
	}
	c.setProvServed(pass.served)
	return out, firstEr
}

// scanOneLedger runs the provenance pass over one ledger file, reading the runs
// it names through the pass's replay cache. A ledger with no operator stamp
// reads no journal at all: the common case costs one file read, the ### CDT-822
// AC2 cost law applied to the record root.
func (c *Chief) scanOneLedger(ctx context.Context, root, path, name string,
	pass *provPass) ([]CardViolation, error) {
	ticket := strings.TrimSuffix(name, ".jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	var (
		out     []CardViolation
		firstEr error
	)
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var card decisionCard
		if jsonUnmarshal([]byte(line), &card) != nil {
			continue
		}
		if !agent.CardNeedsLink(card.DecidedBy, card.Actor) {
			continue
		}
		runID := c.resolveCardRun(ctx, ticket, card.RunID, pass)
		if agent.NewCardLink(pass.states[runID]).
			CardStands(card.DecidedBy, card.Actor, card.TS, card.CorrectionSeq) {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(cardQuarantineRelDir, ticket+".jsonl"))
		if err := c.quarantineLine(root, rel, line); err != nil {
			if firstEr == nil {
				firstEr = err
			}
			continue
		}
		v := CardViolation{
			Ticket: ticket, CardTS: card.TS, Gate: card.Gate, Decision: card.Decision,
			DecidedBy: card.DecidedBy, Actor: card.Actor,
			CorrectionSeq: card.CorrectionSeq, Quarantine: rel,
		}
		st := pass.states[runID]
		if served := servedReason(runID, st); served != "" {
			// No row is legal for this card: serve it from the pass and write
			// nothing (SPEC-044 ### CDT-854 AC3 review 5).
			v.Served = served
			pass.served[provServeKey(runID, ticket)] = append(
				pass.served[provServeKey(runID, ticket)], v)
			out = append(out, v)
			continue
		}
		seq, ts, err := c.journalCardViolation(ctx, runID, violationObservation{
			Ticket: ticket, CardTS: card.TS, Gate: card.Gate, Decision: card.Decision,
			DecidedBy: card.DecidedBy, Actor: card.Actor,
			CorrectionSeq: card.CorrectionSeq, Quarantine: rel,
		}, cardViolationKey(ticket, i, line))
		if err != nil {
			if firstEr == nil {
				firstEr = err
			}
			continue
		}
		v.Seq, v.TS = seq, ts
		out = append(out, v)
	}
	return out, firstEr
}

// servedReason names why the journal carries no row for this card, "" when it
// admits one (SPEC-044 ### CDT-854 AC3 review 5): "unlinked" for a `run_id` the
// pass resolved to no run of this ledger's ticket — writing there would mint a
// run the plane never created — and "terminal" for a run the journal closed,
// whose record admits nothing past terminal.
func servedReason(runID string, st *journal.State) string {
	if runID == "" || st == nil {
		return "unlinked"
	}
	if st.IsTerminal() {
		return "terminal"
	}
	return ""
}

// provServeKey is the serve index of one refusal: the resolved run when the pass
// has one, the ledger's ticket when it does not.
func provServeKey(runID, ticket string) string {
	if runID == "" {
		return "ticket:" + ticket
	}
	return runID
}

// resolveCardRun is the card-run resolver every ledger reading shares
// (SPEC-044 ### CDT-854 AC1/AC3, review 5/6): the card's `run_id` is the run's
// own text, so it resolves to a link source only when the journal carries that
// run AND the run belongs to the ledger's ticket. An empty id, an id outside the
// safe shape, an over-long id, a run with no rows, a replay that fails, and a
// run of another ticket all answer "": the card has no link to read, and the
// reading fails closed. A run's ticket is the pairing the plane wrote when it
// claimed the run, so it is the only ticket a card's link may be read against.
func (c *Chief) resolveCardRun(ctx context.Context, ledgerTicket, cardRunID string,
	pass *provPass) string {
	id := strings.TrimSpace(cardRunID)
	if id == "" || len(id) > maxCardRunIDLen || !ticketIDRE.MatchString(id) {
		return ""
	}
	st, read := pass.states[id]
	if !read {
		st = c.stateOf(ctx, id)
		if pass.states == nil {
			pass.states = map[string]*journal.State{}
		}
		pass.states[id] = st
	}
	if st == nil || st.Ticket != ledgerTicket {
		return ""
	}
	return id
}

// setProvServed swaps in the refusals the last pass could not journal, so the
// serve reads a whole snapshot — an entry the current pass did not re-prove is
// gone, which keeps the run row idempotent per tick and self-cleaning.
func (c *Chief) setProvServed(served map[string][]CardViolation) {
	c.provMu.Lock()
	defer c.provMu.Unlock()
	c.provServed = served
}

// servedViolations is the pass's serve for one run (SPEC-044 ### CDT-854 AC3):
// the refusals kept under the run's id and under its ticket, merged with the
// journal's own rows by card — a card the journal carries names its row, and
// the pass's entry for that same card is not served twice.
func (c *Chief) servedViolations(st *journal.State) []CardViolation {
	if st == nil {
		return nil
	}
	rows := cardViolations(st)
	c.provMu.RLock()
	kept := append([]CardViolation(nil), c.provServed[st.RunID]...)
	kept = append(kept, c.provServed["ticket:"+st.Ticket]...)
	c.provMu.RUnlock()
	for _, v := range kept {
		if v.Served == "" || len(rows) > 0 && carriesCard(rows, v) {
			continue
		}
		rows = append(rows, v)
	}
	return rows
}

// carriesCard reports whether one served row names a card the journal rows
// already carry: the ledger, the card's stamp, and the two stamps that demanded
// the link.
func carriesCard(rows []CardViolation, v CardViolation) bool {
	for _, r := range rows {
		if r.Ticket == v.Ticket && r.CardTS == v.CardTS &&
			r.DecidedBy == v.DecidedBy && r.Actor == v.Actor {
			return true
		}
	}
	return false
}

// stateOf is the run's replayed state, nil for a run the journal carries no
// readable rows for — an unknown id, junk, and a refused replay all answer nil,
// and the empty link that follows refuses every operator card.
//
// The answer carries the resident supervisor's in-memory liveness stamps
// (SPEC-062 AC3): every watch scan that reads a run through this seam — the
// idle-turn scan, the recovery ladders, the runner probe — judges the live
// stamp, the same pair the board row and the checks reading judge, so a
// coalesced row moves no scan's firing instant. The pair is the reading, never
// the write: the state's identity fields (owner, token, status) are the
// journal's, and every write a scan makes re-reads the state inside its own
// transaction.
func (c *Chief) stateOf(ctx context.Context, runID string) *journal.State {
	if runID == "" {
		return nil
	}
	st, err := c.eng.RunState(ctx, runID)
	if err != nil {
		return nil
	}
	return c.liveOverlay(st)
}

// quarantineLine mirrors one refused line into the ticket's quarantine file.
// O_APPEND and one write keep a concurrent pass line-atomic, and a line the
// file already carries is written once — the pass runs on every watch tick.
func (c *Chief) quarantineLine(root, rel, line string) error {
	path := filepath.Join(root, filepath.FromSlash(rel))
	raw, err := os.ReadFile(path)
	if err == nil {
		for _, have := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(have) == line {
				return nil
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		return err
	}
	return f.Sync()
}

// cardViolationKey names one refused card for the journal: the ledger, the card's
// position in it, and a digest of its line. The ledger is append-only
// (SPEC-033 M13), so the position is stable and a re-run of the pass over an
// unchanged ledger writes nothing.
func cardViolationKey(ticket string, index int, line string) string {
	sum := sha256.Sum256([]byte(line))
	return agent.CardProvenanceViolation + ":" + ticket + "#" +
		strconv.Itoa(index) + "#" + hex.EncodeToString(sum[:8])
}

// journalCardViolation writes the named violation on an existing kind — the
// `repair` row, whose payload names the target this ticket introduces
// (SPEC-044 ### CDT-854 AC3; no new event kind). The row rides the resolved run
// that wrote the card, and only such a run: the caller resolved it through the
// ledger's ticket, so no card writes a record onto a run the plane never
// created. AppendChecked is the legality gate and the idempotency gate: the key
// above answers the same seq on a repeat.
func (c *Chief) journalCardViolation(ctx context.Context, runID string,
	obs violationObservation, key string) (int64, string, error) {
	payload, err := json.Marshal(journal.RepairPayload{
		Target:      agent.CardProvenanceViolation,
		Observation: string(jsonMust(obs)),
		Action: "card quarantined to " + obs.Quarantine +
			"; the ledger is untouched and every chiefd card reading ignores it",
	})
	if err != nil {
		return 0, "", err
	}
	ts := journal.FormatTS(c.now())
	ev := journal.Event{
		TS:             ts,
		RunID:          runID,
		Kind:           journal.KindRepair,
		Payload:        payload,
		IdempotencyKey: key,
	}
	seq, _, err := c.eng.AppendChecked(ctx, ev)
	if err != nil {
		return 0, "", err
	}
	return seq, ts, nil
}

// jsonMust marshals a value this package builds by hand — a struct of strings
// and ints, which has no failing case — and answers the empty object as the
// fail-closed shape.
func jsonMust(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

// cardViolations folds the violation rows out of one replayed state — the
// journal half of the serve AC3 names (the run row and the run detail): every
// `repair` row whose target is the named violation, oldest first, decoded back
// into the card it refused. A row whose payload this reading cannot decode still
// serves, with the ticket the state names: a serve never fails on one row.
func cardViolations(st *journal.State) []CardViolation {
	if st == nil || len(st.Repairs) == 0 {
		return nil
	}
	var out []CardViolation
	for _, r := range st.Repairs {
		if r.Target != agent.CardProvenanceViolation {
			continue
		}
		var obs violationObservation
		if json.Unmarshal([]byte(r.Observation), &obs) != nil {
			obs = violationObservation{Ticket: st.Ticket, Quarantine: cardQuarantineRelDir}
		}
		out = append(out, CardViolation{
			Ticket: obs.Ticket, CardTS: obs.CardTS, Gate: obs.Gate,
			Decision: obs.Decision, DecidedBy: obs.DecidedBy, Actor: obs.Actor,
			CorrectionSeq: obs.CorrectionSeq, Quarantine: obs.Quarantine,
			Seq: r.Seq, TS: r.TS,
		})
	}
	return out
}
