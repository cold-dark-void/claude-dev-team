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
	host    hostadapter.Host
	premise string
	title   string
	// sessionID is the newest agent.session row's host session id — the reading
	// the session-liveness seam needs beside the host (SPEC-044 ### CDT-859).
	// It rides the same fold so a watch pass costs no journal decode
	// (SPEC-062 AC4).
	sessionID string
}

// applyDetail folds one event onto the state: the host the start record
// names, the premise its newest agent.premise row carries, and the ticket
// title its ticket.title rows name (CDT-763-C3). The newest row wins on all
// three: a taken-over run carries one start row per attempt, and a resumed
// attempt's premise supersedes its predecessor. The ticket.title outcome
// names no title of its own — the intent-then-outcome order the premise
// follows leaves the intent's title standing within one pair.
func (d *detailState) applyDetail(ev journal.Event) {
	if ev.Kind != journal.KindSideEffect {
		return
	}
	var ef journal.Effect
	if err := jsonUnmarshal(ev.Payload, &ef); err != nil {
		return
	}
	switch ef.Effect {
	case agent.EffectStart:
		// The spawn intent carries the command; the host fold is the
		// same one a correction rides (chief.hostFromJournal). A
		// native probe spawns no host CLI: its intent names the
		// runner type, and the board reads that reading (CDT-763-C4
		// ruling D2a — no hostByCommand widening).
		if ef.IntentSeq != 0 {
			return
		}
		var intent struct {
			Command string `json:"command"`
			Runner  string `json:"runner"`
		}
		if jsonUnmarshal(ef.Intent, &intent) != nil {
			return
		}
		if h, ok := hostByCommand(filepath.Base(intent.Command)); ok {
			d.host = h
		} else if intent.Runner == string(agent.RunnerNative) {
			d.host = hostadapter.Host(agent.RunnerNative)
		}
	case agent.EffectPremise:
		// The outcome payload first, the intent payload after: a pending
		// intent is the crash window the recovery performs (takeover.go).
		raw := ef.Outcome
		if len(raw) == 0 {
			raw = ef.Intent
		}
		var payload struct {
			Premise string `json:"premise"`
		}
		if jsonUnmarshal(raw, &payload) == nil && payload.Premise != "" {
			d.premise = payload.Premise
		}
	case agent.EffectSession:
		// The host session id the session-liveness seam reads (CDT-859): the
		// outcome payload first, the intent payload after, newest row wins —
		// the same rule SessionIDFromEvents applies over a full scan.
		raw := ef.Outcome
		if len(raw) == 0 {
			raw = ef.Intent
		}
		var payload struct {
			SessionID string `json:"session_id"`
		}
		if jsonUnmarshal(raw, &payload) == nil && payload.SessionID != "" {
			d.sessionID = payload.SessionID
		}
	case journal.EffectTicketTitle:
		// The title the workflow's Step 1 journaled (CDT-763-C3). The
		// outcome closes the effect without naming a title, so the
		// intent's title stands within one pair; a newer pair's title
		// supersedes an older one.
		raw := ef.Outcome
		if len(raw) == 0 {
			raw = ef.Intent
		}
		var payload struct {
			Title string `json:"title"`
		}
		if jsonUnmarshal(raw, &payload) == nil && payload.Title != "" {
			d.title = payload.Title
		}
	}
}

// detailFold folds a run's journal rows into the host its start record names,
// the premise its newest agent.premise row carries, and the ticket title its
// ticket.title rows name (CDT-763-C3).
func detailFold(events []journal.Event) (hostadapter.Host, string, string) {
	var d detailState
	for _, ev := range events {
		d.applyDetail(ev)
	}
	return d.host, d.premise, d.title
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
