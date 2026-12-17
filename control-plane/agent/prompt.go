package agent

import (
	"context"
	"fmt"
	"time"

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
	if text == "" {
		return true, nil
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
			wait := a.premiseSessionWait()
			if nowOr(a.Now).Sub(*p.since) < wait {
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
	a.noteFrameID(runID, frame)
	writeErr := proc.Steer(frame)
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
