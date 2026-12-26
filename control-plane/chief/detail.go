package chief

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// RunDetail is one board row: the replayed RunStatus plus the fields the run
// detail view renders (SPEC-045 M7, SPEC-046 M9). Every one of them folds from
// the journal — the premise from the run's agent.premise rows, the host from
// the recorded start argv, the attempt from the run id (M2/M6), the resume
// capability from the host matrix's CapResume cell, and the budget caps from
// the run's run_started row. The in-memory run capture is never a source: a
// chiefd restart loses it, and the detail view is what an operator reads after
// that restart.
type RunDetail struct {
	RunStatus
	// Premise is the work premise the run was sent — the newest
	// agent.premise row's text. Empty when the run carries none. For a
	// ticket route it is the composed command (SPEC-046 M9): the command
	// line the run executes, plus the operator text the route carried
	// (SPEC-045 ### CDT-742 AC2).
	Premise string `json:"premise,omitempty"`
	// Host is the matrix host the run's start record names
	// (claude-code / grok / omp). Empty when no start row names a known
	// host command.
	Host string `json:"host,omitempty"`
	// Attempt is the attempt number the run id names (M2): 1 for a plain
	// ticket slug, N for "<ticket>-r<N>".
	Attempt int `json:"attempt,omitempty"`
	// Title is the ticket title the run's journal names (CDT-763-C3): the
	// store H1 the workflow's Step 1 journaled as its ticket.title intent.
	// Empty when the journal carries none — the board's fallback reading
	// covers the gap, never a fabricated title.
	Title string `json:"title,omitempty"`
	// ResumeSupported is the matrix's CapResume cell for the run's host —
	// the one copy of the verdict (SPEC-045 AC2/AC7). The UI hides the
	// Resume button when it is false.
	ResumeSupported bool `json:"resume_supported"`
	// WallclockCapS and IterationCapS are the budget caps in effect
	// (SPEC-046 M9): the operator's per-run caps the run's run_started row
	// journals, in seconds and stints. 0 means unset — the run keeps the
	// plugin's own budget — and renders absent, the shape every unset state
	// field takes.
	WallclockCapS int64 `json:"wallclock_cap_s,omitempty"`
	IterationCapS int64 `json:"iteration_cap_s,omitempty"`
}

// Details reports every run with its detail fields (SPEC-045 AC3): the board
// rows the run detail view and the ticket grouping read.
func (c *Chief) Details(ctx context.Context) ([]RunDetail, error) {
	runs, err := c.Runs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RunDetail, 0, len(runs))
	for _, rs := range runs {
		out = append(out, c.detailOf(ctx, rs))
	}
	return out, nil
}

// Detail reports one run with its detail fields (SPEC-045 AC3).
func (c *Chief) Detail(ctx context.Context, runID string) (RunDetail, error) {
	rs, err := c.Run(ctx, runID)
	if err != nil {
		return RunDetail{}, err
	}
	return c.detailOf(ctx, rs), nil
}

// detailOf folds the detail fields onto one replayed status. A run with no
// readable rows keeps its status row and gains empty detail fields: the
// detail view never fails because one fold came up empty. The fold reads the
// board cache when the serve that built the row refreshed it (SPEC-044
// ### CDT-822 AC7) and the run's rows when it did not — the same fold, never
// a second decode of rows already served.
func (c *Chief) detailOf(ctx context.Context, rs RunStatus) RunDetail {
	d := RunDetail{RunStatus: rs, Attempt: attemptFromRunID(rs.RunID)}
	if e, ok := c.boardSnapshot(rs.RunID); ok {
		host := e.detail.host
		d.Premise = e.detail.premise
		// The detail's host field shadows the status row's in JSON, so it
		// inherits the row's reading when the journal fold names no host
		// command (CDT-763-C4: the waiting slot's host and the routed start).
		d.Host = string(host)
		if d.Host == "" {
			d.Host = rs.Host
		}
		// The detail's title field shadows the status row's in JSON, so it
		// inherits the row's reading when the journal fold names no title: the
		// row carries the route-time title and the fold's backfill (CDT-789 AC1),
		// and the detail view names the same work the board does.
		d.Title = e.detail.title
		if d.Title == "" {
			d.Title = rs.Title
		}
		d.WallclockCapS, d.IterationCapS = e.caps.wallclockCapS, e.caps.iterationCapS
		if host != "" {
			d.ResumeSupported = hostadapter.ResumeRoute(host)
		}
		return d
	}
	events, err := c.eng.Events(ctx, rs.RunID)
	if err != nil {
		return d
	}
	host, premise, title := detailFold(events)
	d.Premise = premise
	d.Host = string(host)
	if d.Host == "" {
		d.Host = rs.Host
	}
	d.Title = title
	if d.Title == "" {
		d.Title = rs.Title
	}
	d.WallclockCapS, d.IterationCapS = capsFromJournal(events)
	if host != "" {
		d.ResumeSupported = hostadapter.ResumeRoute(host)
	}
	return d
}

// detailState is the fold state of detailFold: one run's host, premise, and
// title readings. The fold state is a value the board cache keeps per run,
// so the incremental fold over the journal's tail applies the same
// per-event rules the full scan applies — one copy of the rule.
type detailState struct {
	host       hostadapter.Host
	premise    string
	premiseRow bool
	title      string
	// sessionID is the newest agent.session row's host session id — the reading
	// the session-liveness seam needs beside the host (SPEC-044 ### CDT-859).
	// It rides the same fold so a watch pass costs no journal decode
	// (SPEC-062 AC4).
	sessionID string
}

// effectPayloads is the decoded envelope shared by event folds and replayed
// effects. The typed readers below keep the payload contract in one place.
type effectPayloads struct {
	effect    string
	intent    []byte
	outcome   []byte
	intentSeq int64
}

func effectPayloadsFromEvent(ev journal.Event) (effectPayloads, bool) {
	if ev.Kind != journal.KindSideEffect {
		return effectPayloads{}, false
	}
	var ef journal.Effect
	if jsonUnmarshal(ev.Payload, &ef) != nil {
		return effectPayloads{}, false
	}
	return effectPayloads{effect: ef.Effect, intent: ef.Intent, outcome: ef.Outcome,
		intentSeq: ef.IntentSeq}, true
}

func effectPayloadsFromRecorded(e journal.RecordedEffect) effectPayloads {
	return effectPayloads{effect: e.Effect, intent: e.Intent, outcome: e.Outcome}
}

type startEffectPayload struct {
	Command string `json:"command"`
	Runner  string `json:"runner"`
}

func startHostFromPayloads(p effectPayloads) (hostadapter.Host, bool) {
	var intent startEffectPayload
	if jsonUnmarshal(p.intent, &intent) != nil {
		return "", false
	}
	if h, ok := hostByCommand(filepath.Base(intent.Command)); ok {
		return h, true
	}
	if intent.Runner == string(agent.RunnerNative) {
		return hostadapter.Host(agent.RunnerNative), true
	}
	return "", false
}

type sessionEffectPayload struct {
	SessionID string `json:"session_id"`
}

func sessionIDFromPayloads(p effectPayloads) string {
	for _, raw := range [][]byte{p.outcome, p.intent} {
		var payload sessionEffectPayload
		if jsonUnmarshal(raw, &payload) == nil && payload.SessionID != "" {
			return payload.SessionID
		}
	}
	return ""
}

type premiseEffectPayload struct {
	Premise string `json:"premise"`
}

func premiseTextFromPayloads(p effectPayloads) string {
	for _, raw := range [][]byte{p.outcome, p.intent} {
		var payload premiseEffectPayload
		if jsonUnmarshal(raw, &payload) == nil && payload.Premise != "" {
			return payload.Premise
		}
	}
	return ""
}

// applyDetail folds one event onto the state: the host the start record
// names, the premise its newest agent.premise row carries (or the claim when
// no row landed), and the ticket title its ticket.title rows name (CDT-763-C3).
// The newest row wins on all three: a taken-over run carries one start row
// per attempt, and a resumed attempt's premise supersedes its predecessor.
func (d *detailState) applyDetail(ev journal.Event) {
	if ev.Kind == journal.KindRunClaimed {
		var claim journal.ClaimPayload
		if jsonUnmarshal(ev.Payload, &claim) == nil && claim.Premise != "" &&
			!d.premiseRow && d.premise == "" {
			d.premise = claim.Premise
		}
		return
	}
	p, ok := effectPayloadsFromEvent(ev)
	if !ok {
		return
	}
	switch p.effect {
	case agent.EffectStart:
		if p.intentSeq != 0 {
			return
		}
		if h, ok := startHostFromPayloads(p); ok {
			d.host = h
		}
	case agent.EffectPremise:
		// Any premise row suppresses the claim fallback, including an empty one.
		// Only a fresh intent clears the previous reading.
		d.premiseRow = true
		if p.intentSeq == 0 {
			d.premise = ""
		}
		if text := premiseTextFromPayloads(p); text != "" {
			d.premise = text
		}
	case agent.EffectSession:
		if id := sessionIDFromPayloads(p); id != "" {
			d.sessionID = id
		}
	case journal.EffectTicketTitle:
		// The outcome closes the effect without naming a title, so the
		// intent's title stands within one pair; a newer pair supersedes it.
		raw := p.outcome
		if len(raw) == 0 {
			raw = p.intent
		}
		var payload struct {
			Title string `json:"title"`
		}
		if jsonUnmarshal(raw, &payload) == nil && payload.Title != "" {
			d.title = payload.Title
		}
	}
}

func foldDetail(events []journal.Event) detailState {
	var d detailState
	for _, ev := range events {
		d.applyDetail(ev)
	}
	return d
}

// detailFold folds a run's journal rows into the host its start record names,
// the premise its newest agent.premise row carries or the claim when no row
// landed, and the ticket title its ticket.title rows name (CDT-763-C3).
func detailFold(events []journal.Event) (hostadapter.Host, string, string) {
	d := foldDetail(events)
	return d.host, d.premise, d.title
}

// takeoverDetailFold reads the host, premise, and premise-row presence from one
// pass over the events the takeover already has.
func takeoverDetailFold(events []journal.Event) (hostadapter.Host, string, bool) {
	d := foldDetail(events)
	return d.host, d.premise, d.premiseRow
}

// capsState is the fold state of capsFromJournal: the budget caps the newest
// run_started row journals (SPEC-046 M7/M9).
type capsState struct {
	wallclockCapS int64
	iterationCapS int64
}

// applyCaps folds one event onto the state. The newest row wins, as in
// detailFold: a taken-over run carries one start row per attempt and each
// re-spawn journals the caps it re-injected. An absent payload, an
// undecodable row, and an unset cap all answer 0 — the run keeps the
// plugin's own budget (SPEC-033 N14).
func (s *capsState) applyCaps(ev journal.Event) {
	if ev.Kind != journal.KindRunStarted {
		return
	}
	var p journal.StartPayload
	if jsonUnmarshal(ev.Payload, &p) != nil {
		return
	}
	s.wallclockCapS, s.iterationCapS = p.WallclockCapS, p.IterationCapS
}

// capsFromJournal reads the budget caps the newest run_started row journals
// (SPEC-046 M7/M9).
func capsFromJournal(events []journal.Event) (wallclockCapS, iterationCapS int64) {
	var s capsState
	for _, ev := range events {
		s.applyCaps(ev)
	}
	return s.wallclockCapS, s.iterationCapS
}

// attemptSuffix is the attempt marker of the M2 run-id allocation: a ticket's
// further runs are "<slug>-r<N>".
const attemptSuffix = "-r"

// attemptFromTail reads the attempt number one attempt suffix's tail names:
// the canonical digits the run-id allocator writes (`%s-r%d`). 0 is a tail
// that names no attempt above the first. The attempt ladder (chief.attemptOf)
// and the detail view read the grammar through here — one copy of the rule.
func attemptFromTail(tail string) int {
	n, err := strconv.Atoi(tail)
	if err != nil || n < 2 || strconv.Itoa(n) != tail {
		return 0
	}
	return n
}

// attemptFromRunID reads the attempt number the run id names (SPEC-045 M2/M6):
// 1 for a plain slug, N for "<slug>-r<N>". An id with no attempt marker — or
// a marker that names no attempt above 1 — is the ticket's first run.
func attemptFromRunID(runID string) int {
	i := strings.LastIndex(runID, attemptSuffix)
	if i < 0 {
		return 1
	}
	if n := attemptFromTail(runID[i+len(attemptSuffix):]); n > 0 {
		return n
	}
	return 1
}
