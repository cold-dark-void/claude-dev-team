package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// promptDelivery is the shared journal-first prompt pipeline's parameter set:
// the session's prompts all ride one render → intent → frame → outcome sequence
// (deliverPrompt), and this names what differs between them — the effect kind,
// the pair's key, how the pending row is read, and what a prompt that never
// reached the child means for the supervision.
//
// The two carriers are the work premise as the session's first turn
// (SPEC-044 CDT-665, Agent.premisePrompt) and the resume's continue prompt
// (SPEC-054 AC8, Agent.continuePrompt).
// ResumeCorrectionPromptPrefix marks a queued correction carried in a resume
// prompt. The agent uses the same marker to bind the prompt's one frame write
// to every carried agent.steer row without writing those rows again.
const ResumeCorrectionPromptPrefix = "Driver correction: "

// ResumeCorrection is one pending ordinary correction carried by a resume.
type ResumeCorrection struct {
	Seq     int64
	Message string
}

// PendingResumeCorrections returns the pending ordinary corrections in journal
// order. Ask-bound rows keep their CDT-883 answer path.
func PendingResumeCorrections(st *journal.State) []ResumeCorrection {
	if st == nil {
		return nil
	}
	var out []ResumeCorrection
	for _, e := range st.Effects {
		if e.Effect != EffectSteer || !e.Pending() {
			continue
		}
		var intent struct {
			Message      string `json:"message"`
			AskRequestID *int   `json:"ask_request_id"`
		}
		if json.Unmarshal(e.Intent, &intent) != nil || intent.AskRequestID != nil {
			continue
		}
		message := SteerCorrectionText(intent.Message)
		if message != "" {
			out = append(out, ResumeCorrection{Seq: e.Seq, Message: message})
		}
	}
	return out
}

type resumeCarriedSteer struct {
	seq int64
}

// SteerCorrectionText reads the operator text out of either a plain correction
// or the legacy host frame stored in an agent.steer intent. Resume prompts carry
// text, never the serialized wire frame.
func SteerCorrectionText(message string) string {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return ""
	}
	var plain string
	if json.Unmarshal([]byte(trimmed), &plain) == nil {
		return plain
	}
	if trimmed[0] != '{' {
		return trimmed
	}
	var frame struct {
		Params struct {
			Message string          `json:"message"`
			Prompt  json.RawMessage `json:"prompt"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return trimmed
	}
	if text := acpwire.ContentText(frame.Params.Prompt); text != "" {
		return text
	}
	if frame.Params.Message != "" {
		return frame.Params.Message
	}
	return trimmed
}

// resumeCarriedSteers returns the pending ordinary corrections whose marked
// text is in this prompt.
func resumeCarriedSteers(st *journal.State, text string) []resumeCarriedSteer {
	var out []resumeCarriedSteer
	for _, correction := range PendingResumeCorrections(st) {
		if resumeCorrectionMarkerPresent(text, correction.Message) {
			out = append(out, resumeCarriedSteer{seq: correction.Seq})
		}
	}
	return out
}

// resumeCorrectionMarkerPresent matches complete marker lines, including a
// multiline correction, so a longer line or prose mention does not carry a row.
func resumeCorrectionMarkerPresent(text, message string) bool {
	markerLines := strings.Split(ResumeCorrectionPromptPrefix+message, "\n")
	promptLines := strings.Split(text, "\n")
	for i := 0; i+len(markerLines) <= len(promptLines); i++ {
		match := true
		for j := range markerLines {
			if promptLines[i+j] != markerLines[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

type promptDelivery struct {
	// effect is the side effect the pair journals, and keyKind the middle of
	// its idempotency key, "agent:<keyKind>:<run>#<attempt>".
	effect  string
	keyKind string

	// text is the prompt this spawn carries, "" when it carries none, and
	// frame renders it onto the wire — nil writes nothing.
	text  string
	frame PremiseFrame

	// since stamps the first render attempt, the loop's own bookkeeping for the
	// bounded session-id poll.
	since *time.Time

	// noRenderer names the pair closed with the frame unwritten because the
	// spawn carries no renderer, and noSession names the same close after the
	// bounded session-id poll expired. Both are records, never a hang.
	noRenderer string
	noSession  string

	// pending answers the row this spawn re-performs — the crash between the
	// intent and the frame — and closed the pair that already landed, so a
	// re-adoption writes no second turn. The key is the attempt's pair key.
	pending func(st *journal.State, key string) *journal.RecordedEffect
	closed  func(st *journal.State, key string) bool

	// rowParts reads the prompt and the attempt out of the pending row, keeping
	// the caller's text and count where the row names neither.
	rowParts func(row *journal.RecordedEffect, text string, attempt int) (string, int)

	// payload renders the intent row's record.
	payload func(text string, attempt int, sessionID string) map[string]any

	// undelivered records a pair closed with the prompt unwritten: the premise
	// names the cause that ends the ride-on (SPEC-044 CDT-671 AC1, bounded
	// only), the continue prompt puts the cause on the diagnostics channel
	// (SPEC-054 AC8). seq is the intent row the close landed.
	undelivered func(runID string, seq int64, cause string, bounded bool)

	// premise is the turn-witness contract of a premise delivery, nil for every
	// other prompt (SPEC-044 ### CDT-884 AC1/AC2/AC4). A host that names a
	// turn-begin witness closes its premise pair on that witness and never on the
	// frame write; a nil witness — the continue prompt, and every premise on a
	// host whose spec names no witness — keeps the write-side closure CDT-665
	// shipped (AC8's fail-open).
	premise *premiseDelivery

	// resumeSuppressesPremiseFallback suppresses the claim fallback and missing-
	// premise halt; an explicit premise still delivers.
	resumeSuppressesPremiseFallback bool

	// witness reads this spawn's two premise-delivery readings in one pass: the
	// MCP-init completion stamp the first prompt waits for, the newest turn-begin
	// witness (the reading a premise pair closes `delivered: true` on), and
	// whether this host names that pair at all. named=false is the host that names
	// no witness — the capture-less start included — and the pair closes on the
	// write.
	witness func() (mcpInitTS, turnBeginTS string, named bool)

	// witnessBound is the whole turn-witness window: the hold on the first prompt
	// while the host's MCP init runs, and the wait for the witness past the frame
	// write, measured on one clock from the tick the frame became renderable
	// (AC9: a named constant with a test seam). One bound, one clock — a host
	// that names MCP init and never completes it spends the bound once, never
	// twice.
	witnessBound time.Duration

	// noTurnBegin is the cause template a premise pair closes with when the
	// witness never lands: it names the bound the %s renders, so the row says
	// what passed (AC4).
	noTurnBegin string
}

// deliverPrompt is the one journal-first prompt pipeline the session's prompts
// ride: render, journal the intent, write the frame to the child's stdin, close
// the outcome. The render comes first because it is a pure computation — the
// pending row must span only the frame write, the microsecond window the
// takeover performs.
//
// The re-delivery rule is the pair's: a pair that CLOSED for this run means the
// session already got its turn, so a takeover re-adoption writes nothing and
// journals no new row (no duplicate turn); an intent left PENDING is the crash
// between the row and the frame, and the re-adoption performs it exactly once,
// from the text the row itself carries — a re-spawn needs no ticket store.
//
// settled=true means this supervision has nothing left to deliver. A frame the
// host cannot render yet retries on the next tick until
// Agent.premiseSessionWait expires, and the pair then closes undelivered with
// the named cause. p.undelivered says what that record means for the run.
func (a *Agent) deliverPrompt(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, p *promptDelivery, sessionID string) (bool, error) {
	st, err := m.State(ctx)
	if err != nil {
		return false, err
	}
	attempt := countEffects(st, EffectStart)
	if attempt < 1 {
		attempt = 1
	}
	// The key names one spawn's pair. It is consumed only on a fresh intent,
	// where the attempt is this spawn's own count.
	key := fmt.Sprintf("agent:%s:%s#%d", p.keyKind, runID, attempt)
	if p.closed(st, key) {
		return true, nil
	}
	pending := p.pending(st, key)
	text := p.text
	if pending != nil {
		// The row names the attempt it opened. A re-adoption closes that pair,
		// so both rows under "…#<attempt>" carry the dead attempt's number — the
		// re-spawn's count would say attempt 2 in the outcome of a pair the
		// intent opened at attempt 1.
		text, attempt = p.rowParts(pending, text, attempt)
	}
	if text == "" && p.effect == EffectPremise && st.Ticket != "" && p.frame != nil && !p.resumeSuppressesPremiseFallback {
		cause := "missing premise text for the ticket run's first-turn frame"
		seq, err := a.settlePrompt(ctx, m, token, runID, key, p, attempt, pending,
			text, sessionID, cause)
		if err != nil {
			return true, err
		}
		p.undelivered(runID, seq, cause, true)
		return true, nil
	}
	if text == "" {
		return true, nil
	}
	carried := resumeCarriedSteers(st, text)
	// CDT-884 AC4: a premise frame this supervision wrote is not a delivered
	// premise. The pair stays open until the host's turn-begin witness lands, so
	// re-entry reads the witness and writes nothing — the prompt the child took
	// is the prompt it took, and the witness is the only thing that closes it.
	if p.premise != nil && p.witness != nil && !p.premise.wroteAt.IsZero() {
		if pending == nil {
			return true, nil
		}
		return a.closePremiseOnWitness(ctx, m, token, runID, p,
			p.premise, pending, attempt, sessionID)
	}

	frame, ok := "", false
	if p.frame != nil {
		frame, ok = p.frame(sessionID, text, attempt)
	}
	if !ok {
		cause := p.noRenderer
		bounded := false
		if p.frame != nil {
			if p.since.IsZero() {
				*p.since = nowOr(a.Now)
			}
			// The poll rides the run's session-id bound: the reload bound on a
			// `session/load` reload, the per-host fresh-start bound on a start
			// (SPEC-070 ### CDT-957 AC1) — the same number the handshake halt names.
			wait := a.sessionIDWait(runID)
			anchor := a.sessionIDAnchor(runID, *p.since)
			if nowOr(a.Now).Sub(anchor) < wait {
				return false, nil
			}
			cause = fmt.Sprintf(p.noSession, wait)
			bounded = true
		}
		seq, err := a.settlePrompt(ctx, m, token, runID, key, p, attempt, pending,
			text, sessionID, cause)
		if err != nil {
			return true, err
		}
		p.undelivered(runID, seq, cause, bounded)
		return true, nil
	}

	seq := int64(0)
	if pending != nil {
		seq = pending.Seq
	} else {
		s, _, err := m.Intent(ctx, a.owner(), token, key, p.effect,
			p.payload(text, attempt, sessionID))
		if err != nil {
			return false, err
		}
		seq = s
	}
	// proc.Steer is the runner's frame writer: one JSON frame line on the
	// child's stdin, the pipe the first turn and a correction already ride.
	//
	// The turn-witness window opens here, on the tick the frame became renderable,
	// and one bound covers the whole of it. Arm (a) of SPEC-044 ### CDT-884 AC2,
	// pinned by probe P-GK-PREMISE: the premise's first prompt rides the tick the
	// host's MCP init completes on — the recorded sessions answered a prompt
	// written before that frame with a local slash hint and no model turn at all.
	// The gate is a bounded hold, never a refusal: a host that names no MCP-init
	// frame (named=false), and one past the bound, get the write on this tick.
	mcpTS, beginTS, named := "", "", false
	if p.witness != nil && p.premise != nil {
		if p.premise.witnessClock.IsZero() {
			p.premise.witnessClock = nowOr(a.Now)
		}
		mcpTS, beginTS, named = p.witness()
		if named && mcpTS == "" &&
			nowOr(a.Now).Sub(p.premise.witnessClock) < p.witnessBound {
			return false, nil
		}
	}
	a.noteFrameID(runID, frame)
	requestID, hasID := frameRequestID(frame)
	if len(carried) > 0 && hasID {
		a.armSteerAnswer(runID, requestID)
		a.armSteerWitness(runID, requestID, frame)
	}
	wroteAt := nowOr(a.Now)
	writeErr := proc.Steer(frame)
	if writeErr != nil && len(carried) > 0 && hasID {
		a.disarmSteerAnswer(runID, requestID)
	}
	if writeErr == nil && len(carried) > 0 {
		if hasID {
			a.markSteerWritten(runID, requestID)
		}
		sd := a.steerDeliveryOf(runID)
		if sd == nil {
			sd = &steerDelivery{}
			a.setSteerDelivery(runID, sd)
		}
		for _, correction := range carried {
			sd.noteSteerWriteFrame(correction.seq, requestID, hasID, wroteAt, frame)
			if !hasID {
				if _, err := m.Outcome(ctx, a.owner(), token, correction.seq, EffectSteer,
					steerWritePayload("")); err != nil {
					return false, err
				}
			}
		}
	}
	if p.witness != nil && p.premise != nil && writeErr == nil && named {
		p.premise.wroteAt = wroteAt
		// Write-to-wire ≠ delivered (AC4): this host names a turn-begin witness,
		// so the frame the child's stdin accepted closes nothing. A witness this
		// stream already carried closes the pair on this tick; none leaves the pair
		// pending and the next tick reads it. A child that dies in that window
		// leaves the pair pending on purpose — the write is never a close, and the
		// pending row is the takeover's cue to perform the premise once (AC8,
		// CDT-665's crash window).
		if witnessIsFresh(beginTS, wroteAt) {
			return true, a.witnessDelivered(ctx, m, token, seq, p, attempt,
				sessionID, beginTS)
		}
		return false, nil
	}
	// AC8's fail-open: the host spec names no turn-begin decoder (named=false),
	// so there is no witness to wait for and the premise keeps the write-side
	// closure CDT-665 shipped.
	outcome := map[string]any{"delivered": writeErr == nil, "attempt": attempt}
	if sessionID != "" {
		outcome["session_id"] = sessionID
	}
	if writeErr != nil {
		outcome["error"] = writeErr.Error()
	}
	if _, err := m.Outcome(ctx, a.owner(), token, seq, p.effect, outcome); err != nil {
		return false, err
	}
	// A frame the child never received is the closed row above, not a failed
	// run: the child is gone, and the exit path names the real cause.
	return true, nil
}

// closePremiseOnWitness closes a premise pair whose frame this supervision wrote
// (SPEC-044 ### CDT-884 AC1/AC4/AC9). The host's turn-begin witness is the
// delivery: its stamp lands beside `delivered: true`, and a witness that landed
// before the frame write is no witness for it. Past the named bound with no
// witness the pair is armed for the halt — the cause that names the bound, and
// the readings the halt leg needs to close the pair, on `delivered: false` with
// `no_turn_begin` (the reading the run's checks row carries,
// journal.State.PremiseNoTurn) or on `delivered: true` when the witness lands in
// the window before the halt's stop (SPEC-065 ### CDT-909 AC5) — never
// `delivered: true` for the write alone.
//
// The wait runs on the window's own clock, the tick the frame became renderable,
// so the MCP-init hold and this witness wait share one bound: a host that names
// MCP init and never emits it spends the bound once.
func (a *Agent) closePremiseOnWitness(ctx context.Context, m *run.Machine, token int64,
	runID string, p *promptDelivery, pd *premiseDelivery, row *journal.RecordedEffect,
	attempt int, sessionID string) (bool, error) {
	if beginTS, begun := witnessBegun(p, pd.wroteAt); begun {
		return true, a.witnessDelivered(ctx, m, token, row.Seq, p, attempt,
			sessionID, beginTS)
	}
	clock := pd.witnessClock
	if clock.IsZero() {
		clock = pd.wroteAt
	}
	if nowOr(a.Now).Sub(clock) < p.witnessBound {
		return false, nil
	}
	cause := fmt.Sprintf(p.noTurnBegin, p.witnessBound)
	// The pair is NOT closed here. The witness can still land between this
	// reading and the stop the undelivered premise issues, and the journal closes
	// one pair with one outcome — a turn that began is work already in flight, so
	// the close rides with the halt, which re-reads the witness immediately
	// before the stop (SPEC-065 ### CDT-909 AC5). The cause is named by the bound
	// in force on this delivery, the reading the halt records (AC4).
	pd.noTurn = &premiseNoTurn{
		p:         p,
		seq:       row.Seq,
		attempt:   attempt,
		sessionID: sessionID,
		cause:     cause,
	}
	pd.undelivered = cause
	return true, nil
}

// settlePremiseAtHalt closes the premise pair the turn-begin bound passed on,
// immediately before the premise-bound halt issues its stop (SPEC-065
// ### CDT-909 AC3/AC4/AC5). The witness gets the last word: one more read of this
// run's capture, and a witness that landed since the bound's reading closes the
// pair `delivered: true` with its stamp and answers begun=true — the child is
// never stopped for the premise bound, and no `premise_undelivered` halt is
// written. With no witness the pair closes `delivered: false` with the cause
// naming the bound in force and answers begun=false: the halt follows.
//
// A pair with nothing armed answers begun=false and writes nothing: the bounded
// session-id poll's cause (SPEC-044 CDT-671 AC1) closes its own pair, and a frame
// that never reached the child has no begun turn to honour.
func (a *Agent) settlePremiseAtHalt(ctx context.Context, m *run.Machine, token int64,
	pd *premiseDelivery) (bool, error) {
	nt := pd.noTurn
	if nt == nil {
		return false, nil
	}
	pd.noTurn = nil
	if beginTS, begun := witnessBegun(nt.p, pd.wroteAt); begun {
		return true, a.witnessDelivered(ctx, m, token, nt.seq, nt.p, nt.attempt,
			nt.sessionID, beginTS)
	}
	return false, a.premiseOutcome(ctx, m, token, nt.seq, nt.p, nt.attempt, nt.sessionID,
		map[string]any{"delivered": false, "error": nt.cause, "no_turn_begin": true,
			"turn_begin_wait_s": boundSeconds(nt.p.witnessBound)})
}

// boundSeconds is a bound in whole seconds, rounded up, never 0: the reading the
// checks row carries names the bound that passed, and a sub-second bound that
// reads 0 s names nothing (SPEC-044 ### CDT-884 AC9).
func boundSeconds(bound time.Duration) int64 {
	s := int64(math.Ceil(bound.Seconds()))
	if s < 1 {
		return 1
	}
	return s
}

// witnessIsFresh reports whether a captured turn-begin witness can be the
// witness for the frame written at wroteAt. The capture stamps at the journal's
// second precision (journal.FormatTS), so the witness of a write lands in the
// write's own second as often as the next: the compare happens at that
// granularity, and a witness stamped in an earlier second predates the frame.
func witnessIsFresh(ts string, wroteAt time.Time) bool {
	at, err := journal.ParseTS(ts)
	return err == nil && !at.Before(wroteAt.Truncate(time.Second))
}

// witnessBegun reads one delivery's capture for the turn-begin witness that
// closes the frame written at wroteAt: the witness stamp, and whether the stream
// names one stamped at or after that write (SPEC-044 ### CDT-884 AC4). A stream
// that names no witness and one that carries a stale stamp both answer false —
// the write alone closes nothing.
func witnessBegun(p *promptDelivery, wroteAt time.Time) (string, bool) {
	_, beginTS, named := p.witness()
	if !named || !witnessIsFresh(beginTS, wroteAt) {
		return "", false
	}
	return beginTS, true
}

// premiseOutcome closes one premise pair with the fields the CDT-884 readings
// need: the attempt and the session every premise row carries, plus what the
// close landed on — the witness's stamp, or the bounded no-turn cause.
func (a *Agent) premiseOutcome(ctx context.Context, m *run.Machine, token int64,
	seq int64, p *promptDelivery, attempt int, sessionID string, outcome map[string]any) error {
	outcome["attempt"] = attempt
	if sessionID != "" {
		outcome["session_id"] = sessionID
	}
	_, err := m.Outcome(ctx, a.owner(), token, seq, p.effect, outcome)
	return err
}

// witnessDelivered closes one premise pair on its turn-begin witness: the one
// outcome a witnessed premise carries — `delivered: true` beside the stamp the
// host's stream named. Every witness close lands here: the tick the frame was
// written, the supervision tick that reads the witness, and the halt's last read
// before its stop (SPEC-044 ### CDT-884 AC4, SPEC-065 ### CDT-909 AC5).
func (a *Agent) witnessDelivered(ctx context.Context, m *run.Machine, token int64,
	seq int64, p *promptDelivery, attempt int, sessionID string, beginTS string) error {
	return a.premiseOutcome(ctx, m, token, seq, p, attempt, sessionID,
		map[string]any{"delivered": true, "turn_begin_ts": beginTS})
}

// settlePrompt closes a prompt pair that will never reach the child: the pair
// lands intent-then-outcome with delivered false and the named cause, so an
// undelivered prompt is visible on the journal and never the pending intent the
// reconciler halts a run for. It answers the intent row's seq for the record.
func (a *Agent) settlePrompt(ctx context.Context, m *run.Machine, token int64,
	runID, key string, p *promptDelivery, attempt int, pending *journal.RecordedEffect,
	text, sessionID, cause string) (int64, error) {
	seq := int64(0)
	if pending == nil {
		s, _, err := m.Intent(ctx, a.owner(), token, key, p.effect,
			p.payload(text, attempt, sessionID))
		if err != nil {
			return 0, err
		}
		seq = s
	} else {
		seq = pending.Seq
	}
	_, err := m.Outcome(ctx, a.owner(), token, seq, p.effect,
		map[string]any{"delivered": false, "attempt": attempt, "error": cause})
	return seq, err
}
