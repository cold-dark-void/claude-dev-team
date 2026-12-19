package chief

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// The Chief's answer verb (SPEC-056 ### CDT-871 AC4): the ruling the Needs-you
// card takes on an open halt. The set is closed — the card's picker offers
// these three and the endpoint refuses every other token.
const (
	AnswerResume = "resume"
	AnswerRework = "rework"
	AnswerStop   = "stop"
)

// AnswerVerbs is the closed verb set, in the order the card's picker shows it.
var AnswerVerbs = []string{AnswerResume, AnswerRework, AnswerStop}

// cardActor is the Chief component's own stamp on the card its Answer click
// writes (SPEC-056 ### CDT-871 SCOPE-Q-3). The driver's actor rule governs the
// correction cards a run writes from a relayed ruling, never this one.
const cardActor = "chief-ui"

// cardDecidedByOperator is the writer's stamp for a ruling that arrived as a
// chiefd correction from an operator (SPEC-044 ### CDT-815).
const cardDecidedByOperator = "operator"

// cardAnswerConfidence is the confidence the Chief records for an operator
// ruling: the answer is stated, not inferred. The writer's own range is 0..100.
const cardAnswerConfidence = "100"

// The answer's input law is the card writer's input law
// (skills/autopilot/append-card.sh): the ruling lands as the card's rationale,
// and the card names the run's workflow, its gate, and its ticket. chiefd rules
// with that law BEFORE it steers, so a ruling the writer would refuse never
// resumes a run and never leaves a journaled answer with no card behind it
// (SPEC-056 ### CDT-871 AC4: every refusal writes nothing).
//
// COPY-ACCEPTED: divergence-expected (SPEC-003 Copy-extract): cardGates,
// cardWorkflows, cardTicketIDPattern, and cardRationaleMaxChars are a
// cross-runtime copy — the writer is bash (its law is a `case` arm, a glob
// guard, and a `[ -le ]` test) and this reader is Go, so the two share no code
// body a helper could own. The divergence is pinned by test, not by trust:
// TestTheAnswersInputLawIsTheCardWritersOwnInputLaw reads the writer's shipped
// bytes and fails when its enum, its ticket-id charset, or its rationale bound
// moves out from under these constants.
const (
	// cardRationaleMaxChars is the writer's bound on the rationale. The writer
	// counts characters (${#RATIONALE}); chiefd counts bytes, the stricter count,
	// so every ruling chiefd accepts is one the writer accepts too.
	cardRationaleMaxChars = 1000
)

// cardTicketIDPattern is the writer's ticket-id pattern, and cardWorkflows and
// cardGates are its closed enums. cardGates is the set answerDecision maps, so
// the picker, the mapping, and the writer state one gate vocabulary.
var (
	cardTicketIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	cardWorkflows       = []string{"orchestrate", "kickoff", "epic"}
	cardGates           = []string{cardGateScopeConfirm, cardGatePlanApprove,
		cardGateShipChoice}
)

// inCardSet reports a closed enum of the writer's.
func inCardSet(set []string, v string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

// validateAnswerRuling reads the ruling against the writer's rationale law: one
// line, no control character, and at most cardRationaleMaxChars. The writer
// refuses each of the three, so a ruling that fails here answers as the caller's
// own malformed input — the typed 400 an empty ruling answers, with nothing
// written (SPEC-056 ### CDT-871 AC4).
func validateAnswerRuling(text string) error {
	if strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: a ruling is one line, with no newline or control "+
			"character in it", ErrInvalid)
	}
	if len(text) > cardRationaleMaxChars {
		return fmt.Errorf("%w: a ruling is at most %d characters, and this one "+
			"is %d", ErrInvalid, cardRationaleMaxChars, len(text))
	}
	return nil
}

// answerCardFields reads the halt's own row against the writer's field law: the
// gate's closed enum (for every verb — rework and stop ride a card too), the
// workflow's closed enum, and the ticket id's charset. A halt whose fields the
// writer would refuse has no card to answer it with, so it is not answerable:
// the typed 409, and nothing written (SPEC-056 ### CDT-871 AC4).
func answerCardFields(rs RunStatus) error {
	if !inCardSet(cardGates, rs.Halt.Gate) {
		return fmt.Errorf("%w: %s names gate %q, outside the card writer's "+
			"scope-confirm|plan-approve|ship-choice", ErrNotAnswerable,
			rs.RunID, rs.Halt.Gate)
	}
	if !inCardSet(cardWorkflows, rs.Workflow) {
		return fmt.Errorf("%w: %s names workflow %q, outside the card writer's "+
			"orchestrate|kickoff|epic", ErrNotAnswerable, rs.RunID, rs.Workflow)
	}
	if !cardTicketIDPattern.MatchString(rs.Ticket) {
		return fmt.Errorf("%w: %s names ticket %q, outside the card writer's "+
			"ticket id", ErrNotAnswerable, rs.RunID, rs.Ticket)
	}
	return nil
}

// AnswerRequest is one ruling on an open halt.
type AnswerRequest struct {
	RunID string `json:"run_id"`
	// Text is the ruling. It rides the correction frame verbatim and lands as
	// the decision card's rationale.
	Text string `json:"text"`
	// Verb is one of AnswerVerbs.
	Verb string `json:"verb"`
}

// AnswerResult is the accepted ruling: the answer's journal row, the link the
// card names, and where the run stands after the verb.
type AnswerResult struct {
	RunID string `json:"run_id"`
	// Seq is the journal seq of the agent.steer intent row the answer landed as
	// — the card's own seq, since it is the link the card names.
	Seq int64 `json:"seq"`
	// CorrectionSeq repeats that seq as the decision card names it
	// (SPEC-044 ### CDT-854 AC1's link law).
	CorrectionSeq int64 `json:"correction_seq"`
	// Gate is the halt's gate, and Decision the verdict the verb mapped to.
	Gate     string `json:"gate"`
	Decision string `json:"decision"`
	// State is the run's state after the verb landed.
	State string `json:"state"`
}

// answerDecision maps the verb to the gate's card verdict (SPEC-056
// ### CDT-871 AC4): resume answers the gate's clean answer, rework orders
// another pass, stop lands the terminal halt. The gate vocabulary is the card
// writer's closed set, so a gate outside it is a named refusal — chiefd keeps no
// copy of the ladder.
func answerDecision(gate, verb string) (string, error) {
	switch verb {
	case AnswerRework:
		return cardDecisionRework, nil
	case AnswerStop:
		return cardDecisionHalt, nil
	case AnswerResume:
		switch gate {
		case cardGateScopeConfirm:
			return cardDecisionProceed, nil
		case cardGatePlanApprove:
			return cardDecisionApprove, nil
		case cardGateShipChoice:
			return cardDecisionPR, nil
		}
	}
	return "", fmt.Errorf("%w: no card verdict for gate %q and verb %q",
		ErrInvalid, gate, verb)
}

// Answer rules one open halt (SPEC-056 ### CDT-871 AC4). The order is the AC's:
// the ruling is validated against the card writer's own input law, the run is
// read without writing, and only an open halt — a row the board serves
// needs_operator with a served halt, carrying the fields the writer accepts —
// reaches the writes. Every refusal writes nothing: no card, no journal row, and
// the run is not resumed.
//
// The accepted answer is the run's correction: it rides the shipped steer path
// (Chief.Correct), which journals the agent.steer intent row and resumes a run
// parked at halted:workflow_halt (SPEC-044 CDT-731 AC3). The card the plugin's
// one writer appends names that row's seq as its correction_seq — the link that
// makes an operator card stand (SPEC-044 ### CDT-854 AC1) — and the verb lands
// last: resume and rework leave the run to the resumed attempt, stop closes it
// through the shipped stop verb.
func (c *Chief) Answer(ctx context.Context, req AnswerRequest) (AnswerResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return AnswerResult{}, fmt.Errorf("%w: an answer needs the ruling text", ErrInvalid)
	}
	if !isAnswerVerb(req.Verb) {
		return AnswerResult{}, fmt.Errorf("%w: verb %q is outside resume|rework|stop",
			ErrInvalid, req.Verb)
	}
	if err := validateAnswerRuling(text); err != nil {
		return AnswerResult{}, err
	}
	// The refusal read takes the non-writing status read: the board's own serve
	// backfills a title row (SPEC-045 ### CDT-789 AC1), and a read that stands in
	// front of a refusal leaves the journal as it found it.
	rs, err := c.runReadOnly(ctx, req.RunID)
	if err != nil {
		return AnswerResult{}, err
	}
	if rs.Halt == nil || !rs.NeedsOperator {
		return AnswerResult{}, fmt.Errorf("%w: %s is %s", ErrNotAnswerable,
			req.RunID, rs.State)
	}
	if rs.Halt.Gate == "" {
		// No gate asked, so there is no verdict to record: the card writer's
		// gate vocabulary is the plugin's, and chiefd never invents one.
		return AnswerResult{}, fmt.Errorf("%w: %s is parked on a halt that names no gate",
			ErrNotAnswerable, req.RunID)
	}
	if err := answerCardFields(rs); err != nil {
		return AnswerResult{}, err
	}
	decision, err := answerDecision(rs.Halt.Gate, req.Verb)
	if err != nil {
		return AnswerResult{}, err
	}

	if err := c.Correct(ctx, CorrectRequest{RunID: req.RunID, Message: text}); err != nil {
		return AnswerResult{}, err
	}
	seq, err := c.answerLink(ctx, req.RunID, text)
	if err != nil {
		return AnswerResult{}, err
	}
	if err := c.cards.AppendCard(ctx, CardRecord{
		Workflow:      rs.Workflow,
		TicketID:      rs.Ticket,
		Gate:          rs.Halt.Gate,
		Decision:      decision,
		DecidedBy:     cardDecidedByOperator,
		RunID:         req.RunID,
		Actor:         cardActor,
		Rationale:     text,
		CorrectionSeq: seq,
	}); err != nil {
		return AnswerResult{}, fmt.Errorf("chief: the answer card did not land: %w", err)
	}

	if req.Verb == AnswerStop {
		if _, err := c.Stop(ctx, req.RunID); err != nil {
			return AnswerResult{}, err
		}
	}
	state := rs.State
	if after, err := c.Run(ctx, req.RunID); err == nil {
		state = after.State
	}
	return AnswerResult{
		RunID: req.RunID, Seq: seq, CorrectionSeq: seq,
		Gate: rs.Halt.Gate, Decision: decision, State: state,
	}, nil
}

// isAnswerVerb reports the closed verb set.
func isAnswerVerb(verb string) bool {
	for _, v := range AnswerVerbs {
		if v == verb {
			return true
		}
	}
	return false
}

// answerLink reads the journal seq of the correction the answer just landed as:
// the newest agent.steer row carrying the ruling's text. The card cannot stand
// without it (SPEC-044 ### CDT-854 AC1), so a correction that journaled no row
// is a named failure, and the card is never written with a link chiefd made up.
//
// The read rides behind the steer verb, which journals the intent row before it
// returns, so the row the answer wrote is in the set this reads. The newest
// match is the pair this answer wrote: a repeated ruling re-reads the newest row
// carrying it, which is the one its own steer wrote.
func (c *Chief) answerLink(ctx context.Context, runID, text string) (int64, error) {
	cs, err := c.Corrections(ctx, runID)
	if err != nil {
		return 0, err
	}
	seq := int64(0)
	for _, corr := range cs {
		// The row carries the ruling as the host's frame wrapped it, so the
		// match is the text the answer sent, not an equality on the frame.
		if strings.Contains(corr.Message, text) && corr.Seq > seq {
			seq = corr.Seq
		}
	}
	if seq == 0 {
		return 0, fmt.Errorf(
			"chief: the answer to %s journaled no agent.steer row to link the card to",
			runID)
	}
	return seq, nil
}
