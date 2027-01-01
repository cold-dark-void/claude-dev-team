package chief

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// The host-session liveness reading (SPEC-044 ### CDT-859 AC1). The lease
// heartbeat is the node-agent supervisor's, never the model session's, so a run
// whose session stopped working keeps beating and the checks reading calls it
// alive. This reading is the session's own, taken from four sources the host
// writes: its event log, its running-subagent tree, its transcript, and its
// worktree commits.
//
// SessionLiveness is the seam the idle-turn scan reads through, so the reading
// is one interface and every host answers it — a host with no wired reader
// answers the explicit no-reading result.

// The session event vocabulary of the Grok session's events.jsonl, in the
// host's own words: a turn, the tool calls inside it, and the turn's end.
const (
	sessionEventTurnStarted   = agent.SessionEventTurnStarted
	sessionEventToolStarted   = agent.SessionEventToolStarted
	sessionEventToolCompleted = agent.SessionEventToolCompleted
	sessionEventTurnEnded     = agent.SessionEventTurnEnded
	// sessionOutcomeCompleted is the turn-end outcome that names a turn that
	// ended clean: a cancelled or failed turn is a session the host stopped,
	// not one that finished its work.
	sessionOutcomeCompleted = "completed"
	// sessionOutcomeCancelled and sessionOutcomeError are the two turn ends the
	// host stopped short (SPEC-044 ### CDT-860 AC3, AC7): the cancelled one
	// carries the mid-turn abort's category and trigger, the error one names
	// nothing, so its kind is read from the update stream beside it.
	sessionOutcomeCancelled = "cancelled"
	sessionOutcomeError     = "error"
	// sessionCancellationMidTurnAbort and sessionCancellationTriggerShutdown are
	// the host's own words on the S118 shape: a turn the host stopped mid-way
	// because it was shutting down. The session that ends this way starts no new
	// turn on its own (SPEC-044 ### CDT-860 AC3).
	sessionCancellationMidTurnAbort    = "mid_turn_abort"
	sessionCancellationTriggerShutdown = "shutdown"
	// sessionUpdatesFile is the session's ACP update stream — the file beside
	// events.jsonl that carries the frame the host completed a turn with, and
	// with it the turn's stop reason and, for an errored turn, its error kind.
	sessionUpdatesFile = "updates.jsonl"
	// sessionUpdateTurnCompleted and sessionStopReasonError are the update
	// stream's own words for a turn that ended in error.
	sessionUpdateTurnCompleted = agent.SessionUpdateTurnCompleted
	sessionStopReasonError     = "error"
	// subagentStatusRunning is the meta.json status word of a helper agent the
	// host session is still waiting on.
	subagentStatusRunning = agent.SubagentStatusRunning
)

// The turn-error kinds of SPEC-044 ### CDT-860 AC7, pinned from host evidence.
//
// Pinned 2026-12-21 from this machine: the update stream's errored turn frame is
// `{"sessionUpdate":"turn_completed","stop_reason":"error","agent_result":…,
// "error_kind":…}`, and the max_tokens truncation is recorded in the tree's live
// fixture (control-plane/agent/agent_test.go's recordedR717TurnEndFrame) as
// `"stop_reason":"error","agent_result":"response truncated by max_tokens",
// "error_kind":"max_tokens_truncation"`. Both spellings of that family qualify.
//
// `loop-guard` does NOT: no such token appears in any host update stream, event
// log, or the host binary on this machine — the only occurrences are the driver's
// own skill prose echoing it. It is therefore unqualified, and an unlisted kind
// triggers nothing (AC7's fail-closed rule). The gap is reported as a follow-up.
var turnErrorKinds = map[string]bool{
	"max_tokens":            true,
	"max_tokens_truncation": true,
}

// subagentPromptPrefix opens the system prompt of a Grok Build subagent session.
// A session that opens with it is a helper session: it never stands in for the
// run's parent session, and the reading of a parent that resolves to one is no
// reading (SPEC-044 ### CDT-859 AC1).
const subagentPromptPrefix = "You are a Grok Build subagent"

// subagentPromptBound bounds the head of system_prompt.txt the prefix check
// reads: the prefix is the file's opening line, so a read of the whole prompt
// (which the host fills with the agent definition) is never needed.
const subagentPromptBound = 512

// Liveness is one run's host-session reading (SPEC-044 ### CDT-859 AC1). It is
// the four sources in one row, and the two answers the idle scan judges on:
// TurnEnded, the last session event is a completed turn, and SubagentRunning.
//
// A tree this reading cannot read is the explicit no-reading result: Readable
// is false, Reason names why, and every derived answer is the closed one. It is
// never an error and never a false idle — an absent session, an unreadable
// event log, and a path outside the host's session tree all answer the same way.
type Liveness struct {
	// Host is the host the run's start record names; the empty string names a
	// run whose start record names no known host command.
	Host string `json:"host"`
	// SessionID is the journaled host session id the reading is taken by,
	// folded the way the takeover and the output tail fold it.
	SessionID string `json:"session_id,omitempty"`
	// Readable is true when the session tree answered: the reading below is
	// then the session's own words. false is the no-reading result.
	Readable bool `json:"readable"`
	// Reason names why the tree answered nothing, and nothing more.
	Reason string `json:"reason,omitempty"`

	// EventsSource is the events.jsonl the event answers came from.
	EventsSource string `json:"events_source,omitempty"`
	// LastEventTS, LastEventKind, and LastEventOutcome are the newest event in
	// that log: a turn start, a tool call, or the end of a turn.
	LastEventTS      string `json:"last_event_ts,omitempty"`
	LastEventKind    string `json:"last_event_kind,omitempty"`
	LastEventOutcome string `json:"last_event_outcome,omitempty"`

	// MidTurnHalted is the S118 shape of SPEC-044 ### CDT-860 AC3: the newest
	// event is a turn end the host cancelled mid-turn on a shutdown. Such a
	// session starts no turn of its own, so the boundary frame a queued
	// correction would wait for never lands.
	MidTurnHalted bool `json:"mid_turn_halted"`
	// TurnEnded is the scan's first answer: the newest event is a turn end with
	// the completed outcome.
	TurnEnded bool `json:"turn_ended"`
	// Working is the current structured turn/tool/update/subagent reading used
	// by correction delivery; it is not an idle-turn verdict.
	Working bool `json:"-"`
	// BrokenToolChain names the structured shape of the final turn when its
	// event sequence did not finish a tool call. BrokenToolTurnEndTS is the
	// turn-end stamp; HealthyToolTurnEndTS is internal chain-reset evidence.
	BrokenToolChain      bool   `json:"broken_tool_chain,omitempty"`
	BrokenToolShape      string `json:"broken_tool_shape,omitempty"`
	BrokenToolTurnEndTS  string `json:"broken_tool_turn_end_ts,omitempty"`
	HealthyToolTurnEndTS string `json:"-"`

	// TurnErrorTS, TurnErrorKind, TurnErrorDetail, and TurnErrorSource are the
	// turn-error evidence of SPEC-044 ### CDT-860 AC7: the newest turn end the
	// host ended in error, the error kind the update stream recorded for it, the
	// frame's own result text, and the file that record came from. An errored
	// turn with no readable kind names no kind, and no kind qualifies.
	TurnErrorTS     string `json:"turn_error_ts,omitempty"`
	TurnErrorKind   string `json:"turn_error_kind,omitempty"`
	TurnErrorDetail string `json:"turn_error_detail,omitempty"`
	TurnErrorSource string `json:"turn_error_source,omitempty"`

	// SubagentRunning is the second answer: a helper agent's meta.json still
	// says running, so the session waits on real work.
	SubagentRunning bool `json:"subagent_running"`
	// SubagentsSource is the subagent directory the rows were read from.
	SubagentsSource string `json:"subagents_source,omitempty"`

	// OutputTS is the run's transcript last-write time (SPEC-045 M7's file, the
	// same read the output pane takes). An absent transcript names no time.
	OutputTS string `json:"output_ts,omitempty"`
	// CommitTS is the newest commit time on the run's worktree — the branch or
	// slug that names the run's ticket — and CommitRef names what carried it.
	// No worktree for the ticket names no commit, never another run's.
	CommitTS  string `json:"commit_ts,omitempty"`
	CommitRef string `json:"commit_ref,omitempty"`
}

// noLiveness is the explicit no-reading result of SPEC-044 ### CDT-859 AC1:
// every derived answer is the closed one, so a host that is not wired and a tree
// that cannot be read can never raise a finding.
func noLiveness(host hostadapter.Host, sessionID, reason string) Liveness {
	return Liveness{Host: string(host), SessionID: sessionID, Reason: reason}
}

// turnEndStamp selects the episode stamp for either the ordinary or broken
// turn reading. The broken shape carries its own turn-end stamp.
func (l Liveness) turnEndStamp() string {
	if l.BrokenToolChain {
		return l.BrokenToolTurnEndTS
	}
	return l.LastEventTS
}

// idleTurnAt reports whether the reading is the idle turn the scan raises: a
// completed turn end, or a structured broken turn end of any outcome, with no
// helper agent running and the applicable bound passed. An unreadable tree, an
// unparseable stamp, and a turn that ended inside the bound all answer false.
func (l Liveness) idleTurnAt(now time.Time, bound time.Duration) bool {
	if !l.Readable || l.SubagentRunning || (!l.TurnEnded && !l.BrokenToolChain) {
		return false
	}
	stamp := l.turnEndStamp()
	if stamp == "" {
		return false
	}
	ts, err := journal.ParseTS(stamp)
	if err != nil {
		return false
	}
	return !now.Before(ts.Add(bound))
}

// SessionLiveness is the host-session liveness seam (SPEC-044 ### CDT-859 AC1):
// one reading per run, taken from the host's own session tree. It answers an
// error only for a journal this reading cannot read at all; every session-tree
// failure is the no-reading result inside Liveness.
type SessionLiveness interface {
	Liveness(ctx context.Context, st *journal.State) (Liveness, error)
}

// grokLiveness is the built-in reader: the Grok session tree, selected by the
// run's host. Claude Code and omp answer the explicit no-reading result —
// unwired here, never a guessed liveness.
type grokLiveness struct{ c *Chief }

// Liveness reads one run's Grok session tree. The host comes from the run's
// start record and the session id from its journaled agent.session rows — both
// readings the board's detail fold already carries, so a watch pass over the
// warm model decodes no journal row (SPEC-062 AC4). A run the cache does not
// carry — a cold model, a run this serve never folded — reads its own rows,
// the smaller walk the reader took before the model existed, never a wider
// answer. The four sources are read off the session directory the two resolve.
func (g grokLiveness) Liveness(ctx context.Context, st *journal.State) (Liveness, error) {
	if st == nil {
		return noLiveness("", "", "the reading names no run"), nil
	}
	var host hostadapter.Host
	sessionID := ""
	if d, ok := g.c.cachedDetail(st.RunID); ok {
		host, sessionID = d.host, d.sessionID
	} else {
		events, err := g.c.eng.Events(ctx, st.RunID)
		if err != nil {
			return Liveness{}, err
		}
		h, _, _ := detailFold(events)
		host, sessionID = h, SessionIDFromEvents(events)
	}
	if host == "" {
		return noLiveness(host, sessionID,
			"the run's start record names no known host command: there is no session tree to read"), nil
	}
	if host != hostadapter.HostGrok {
		return noLiveness(host, sessionID,
			fmt.Sprintf("%s carries no session-liveness reader here", host)), nil
	}
	if sessionID == "" {
		return noLiveness(host, sessionID,
			"the journal names no host session id for the run"), nil
	}
	dir, reason := sessionDirLocate(host, sessionID)
	if dir == "" {
		return noLiveness(host, sessionID, reason), nil
	}
	if subagentSession(filepath.Join(dir, "system_prompt.txt")) {
		return noLiveness(host, sessionID,
			fmt.Sprintf("the session %s is a subagent session: it never stands in for the run's session",
				sessionID)), nil
	}

	working, subagentRunning := agent.SessionWorkingTurnSignalsAt(string(host), sessionID,
		sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd}, g.c.now())
	l := Liveness{Host: string(host), SessionID: sessionID,
		Working: working, SubagentRunning: subagentRunning}
	evPath := filepath.Join(dir, "events.jsonl")
	last, evReason := newestSessionEvent(evPath)
	l.EventsSource = evPath
	if last.Type == "" {
		// No readable event: the reading answers nothing about the turn, and
		// the other three sources ride along as the honest empty row.
		l.Reason = evReason
		return l, nil
	}
	l.Readable = true
	l.LastEventTS, l.LastEventKind, l.LastEventOutcome = last.TS, last.Type, last.Outcome
	l.TurnEnded = last.Type == sessionEventTurnEnded && last.Outcome == sessionOutcomeCompleted
	// The two readings CDT-860 adds ride the same newest event, so the ladder and
	// the idle finding read one session tree once per tick, never twice.
	l.MidTurnHalted = last.midTurnAbort()
	if last.Outcome == sessionOutcomeError {
		if ts, at, ok := last.turnEndAt(); ok {
			l.TurnErrorTS = ts
			kind, detail, source := turnErrorEvidence(dir, at)
			l.TurnErrorKind, l.TurnErrorDetail, l.TurnErrorSource = kind, detail, source
		}
	}

	// A session with no subagents directory is a session with no helper running
	// — the reading's own ground, not a failure, so no reason is named.
	if dir, _ := subagentsLocate(host, sessionID); dir != "" {
		l.SubagentsSource = dir
	}
	if last.Type == sessionEventTurnEnded && !l.SubagentRunning {
		l.readBrokenToolChain(evPath, last)
	}

	if path, _ := transcriptLocate(host, sessionID); path != "" {
		if info, err := os.Stat(path); err == nil {
			l.OutputTS = journal.FormatTS(info.ModTime().UTC())
		}
	}

	// The worktree read is the one git cost of this reading, and it rides only
	// the candidate: a session whose newest event is a turn start or a tool
	// call, and one a helper is still running, are never the idle turn, and a
	// per-tick `git log` per running run is the per-row cost law the board
	// already refuses (SPEC-044 ### CDT-822 AC2).
	if l.TurnEnded && !l.SubagentRunning {
		if ts, ref, ok := g.c.worktreeCommitForTicket(st.Ticket); ok {
			l.CommitTS, l.CommitRef = ts, ref
		}
	}
	return l, nil
}

const (
	BrokenToolChainToolLessCompleted   = "tool_less_completed"
	BrokenToolChainOrphanedToolStarted = "orphaned_tool_started"
)

// brokenToolChainTurn is the structured event sequence of one turn. The
// parser keeps counts, never assistant text or a rendered tool call.
type brokenToolChainTurn struct {
	toolStarted   int
	toolCompleted int
	pending       int
	endRaw        string
	endTS         string
	outcome       string
	shape         string
	healthyBefore string
}

// readBrokenToolChain reads only events.jsonl. A tool-less completed turn and
// an unmatched tool_started are the two broken shapes; a completed pair before
// a healthy turn end is retained solely to reset a later broken chain.
func (l *Liveness) readBrokenToolChain(path string, last sessionEventLine) {
	lines, _, err := tailFile(path, MaxOutputLines)
	if err != nil {
		return
	}
	var current brokenToolChainTurn
	active := false
	var final *brokenToolChainTurn
	latestHealthy := ""
	for _, line := range lines {
		var ev sessionEventLine
		if jsonUnmarshal([]byte(strings.TrimSpace(line)), &ev) != nil {
			continue
		}
		switch ev.Type {
		case sessionEventTurnStarted:
			current = brokenToolChainTurn{}
			active = true
		case sessionEventToolStarted:
			if active {
				current.toolStarted++
				current.pending++
			}
		case sessionEventToolCompleted:
			if active {
				current.toolCompleted++
				if current.pending > 0 {
					current.pending--
				}
			}
		case sessionEventTurnEnded:
			if !active {
				continue
			}
			canonical, _, ok := hostStamp(ev.TS)
			if !ok {
				active = false
				final = nil
				continue
			}
			current.endRaw = strings.TrimSpace(ev.TS)
			current.endTS = canonical
			current.outcome = ev.Outcome
			final = nil
			switch {
			case current.pending > 0:
				current.healthyBefore = latestHealthy
				latestHealthy = ""
				current.shape = BrokenToolChainOrphanedToolStarted
				final = &current
			case current.toolStarted == 0 && current.toolCompleted == 0 && current.outcome == sessionOutcomeCompleted:
				current.healthyBefore = latestHealthy
				latestHealthy = ""
				current.shape = BrokenToolChainToolLessCompleted
				final = &current
			case current.toolStarted > 0 && current.toolCompleted > 0 && current.outcome == sessionOutcomeCompleted:
				latestHealthy = canonical
			}
			active = false
		}
	}
	if final == nil || final.endRaw != strings.TrimSpace(last.TS) {
		return
	}
	l.BrokenToolChain = true
	l.BrokenToolShape = final.shape
	l.BrokenToolTurnEndTS = final.endTS
	l.HealthyToolTurnEndTS = final.healthyBefore
}

// sessionEventLine is one line of the session's events.jsonl: the host's own
// keys for the stamp, the event kind, and the outcome a turn-end carries.
// The two cancellation keys are the host's own words on a turn it stopped
// (SPEC-044 ### CDT-860 AC3). Every other key is data this reading never takes.
type sessionEventLine struct {
	TS      string `json:"ts"`
	Type    string `json:"type"`
	Outcome string `json:"outcome"`
	// CancellationCategory names the class of the host's stop, and Trigger the
	// event that caused it — the pair the mid-turn abort carries and no other
	// turn end writes.
	CancellationCategory string `json:"cancellation_category"`
	CancellationContext  struct {
		Trigger string `json:"trigger"`
	} `json:"cancellation_context"`
}

// turnEndAt is the reading of one event line as the end of a turn: the stamp in
// the record's canonical form, so a turn-end stamp from the host's millisecond
// log compares with the journaled stamps the ladders key their episodes on.
func (e sessionEventLine) turnEndAt() (string, time.Time, bool) {
	if e.Type != sessionEventTurnEnded {
		return "", time.Time{}, false
	}
	return hostStamp(e.TS)
}

// hostStamp parses one host session stamp and answers it in the record's
// canonical form. The host writes two shapes: the canonical second-precision
// form and the millisecond form (`2026-12-20T12:10:38.634Z`) its event log
// carries, so both are read and one canonical answer is given. A stamp in
// neither form answers false — the reading names no episode for it.
func hostStamp(s string) (string, time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", time.Time{}, false
	}
	// Go's RFC3339 parser accepts a fractional second the layout does not name,
	// so the host's millisecond stamps parse here too. Both forms answer the
	// record's own canonical stamp — an episode key is a stamp of record, and
	// the record's stamps are second precision.
	if canonical, err := journal.ParseTS(s); err == nil {
		return journal.FormatTS(canonical), canonical, true
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "", time.Time{}, false
	}
	return journal.FormatTS(at), at.UTC(), true
}

// midTurnAbort reports whether one event line is the S118 shape: a turn end the
// host cancelled mid-turn because it was shutting down
// (SPEC-044 ### CDT-860 AC3).
func (e sessionEventLine) midTurnAbort() bool {
	return e.Type == sessionEventTurnEnded && e.Outcome == sessionOutcomeCancelled &&
		e.CancellationCategory == sessionCancellationMidTurnAbort &&
		e.CancellationContext.Trigger == sessionCancellationTriggerShutdown
}

// turnErrorFrame is one line of the session's updates.jsonl: the update stream's
// own keys for the stamp, the completed-turn frame, its stop reason, and the
// error kind an errored turn carries. `timestamp` is unix seconds and
// `timestamp_us` its microsecond form; both are data, never code.
type turnErrorFrame struct {
	TimestampUs int64 `json:"timestamp_us"`
	Method      string
	Params      struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			StopReason    string `json:"stop_reason"`
			AgentResult   string `json:"agent_result"`
			ErrorKind     string `json:"error_kind"`
		} `json:"update"`
	} `json:"params"`
}

// turnErrorWindowS bounds the pairing of an events.jsonl turn end with the
// update stream's frame that completed it: the two logs record the same turn
// within one second on the host, and a frame that lands outside the window is
// not this turn's kind. The pairing fails closed.
const turnErrorWindowS = 5

// turnErrorEvidence pairs the session's errored turn end with the kind the
// update stream recorded for it. It answers the kind, the frame's text, and the
// file it came from; an absent stream, a frame outside the pairing window, and a
// frame that names no kind all answer the empty kind — which qualifies as
// nothing (SPEC-044 ### CDT-860 AC7's fail-closed rule).
func turnErrorEvidence(dir string, at time.Time) (kind, detail, source string) {
	path := filepath.Join(dir, sessionUpdatesFile)
	lines, _, err := tailFile(path, MaxOutputLines)
	if err != nil {
		return "", "", ""
	}
	bestKind, bestDetail, bestSec := "", "", int64(0)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var f turnErrorFrame
		if jsonUnmarshal([]byte(line), &f) != nil {
			continue
		}
		u := f.Params.Update
		if u.SessionUpdate != sessionUpdateTurnCompleted || u.StopReason != sessionStopReasonError {
			continue
		}
		sec := f.TimestampUs / 1_000_000
		if f.TimestampUs <= 0 || sec < at.Unix()-turnErrorWindowS || sec > at.Unix()+turnErrorWindowS {
			continue
		}
		if strings.TrimSpace(u.ErrorKind) != "" {
			bestKind, bestDetail = strings.TrimSpace(u.ErrorKind), u.AgentResult
		}
		if sec >= bestSec {
			bestSec = sec
		}
	}
	return bestKind, bestDetail, path
}

// turnErrorAt is the turn-error episode's identity (SPEC-044 ### CDT-860 AC7):
// the errored turn-end stamp, and true only when the host's own kind qualifies.
// An unreadable tree, an absent error, an absent kind, an unlisted kind, and a
// session a helper is still running all answer false — the reading triggers
// nothing on evidence it cannot prove.
func (l Liveness) turnErrorAt() (string, bool) {
	if !l.Readable || l.SubagentRunning || l.TurnErrorTS == "" {
		return "", false
	}
	return l.TurnErrorTS, turnErrorKinds[l.TurnErrorKind]
}

// knownSessionEvent reports whether one event line names a kind the reading
// tracks; the host writes bookkeeping lines beside the four, and a line the
// reading does not know is not the session's newest activity.
func knownSessionEvent(kind string) bool {
	switch kind {
	case sessionEventTurnStarted, sessionEventToolStarted,
		sessionEventToolCompleted, sessionEventTurnEnded:
		return true
	}
	return false
}

// newestSessionEvent reads the tail of one session's events.jsonl and answers
// its newest tracked event. The tail read is the bounded one the output pane
// uses (the line bound and the byte cap), so a long-lived session costs one
// bounded read per watch tick. An absent, unreadable, or event-less file answers
// the empty line and the reason the scan never fires.
//
// The newest event is the greatest stamp, and within one stamp the last line
// wins: the host appends in order, so the line at the end is the one that
// happened last inside a second.
func newestSessionEvent(path string) (sessionEventLine, string) {
	lines, _, err := tailFile(path, MaxOutputLines)
	if err != nil {
		return sessionEventLine{}, fmt.Sprintf("the session events at %s are unreadable: %v", path, err)
	}
	var best sessionEventLine
	var bestTS time.Time
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev sessionEventLine
		if jsonUnmarshal([]byte(line), &ev) != nil {
			continue
		}
		ev.TS = strings.TrimSpace(ev.TS)
		ev.Type = strings.TrimSpace(ev.Type)
		if !knownSessionEvent(ev.Type) {
			continue
		}
		ts, err := journal.ParseTS(ev.TS)
		if err != nil {
			continue
		}
		if best.Type == "" || !ts.Before(bestTS) {
			best, bestTS = ev, ts
		}
	}
	if best.Type == "" {
		return sessionEventLine{}, fmt.Sprintf("no session event in the tail of %s names a readable timestamp", path)
	}
	return best, ""
}

// subagentSession reports whether one session's system_prompt.txt opens with
// the Grok Build subagent preamble. An unreadable file answers false: the
// prefix check refuses a session it can prove is a helper, and a session whose
// prompt it cannot read stays the run's own candidate — the events tree of a
// helper session resolves through the run's journaled id, never through a scan.
func subagentSession(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if len(raw) > subagentPromptBound {
		raw = raw[:subagentPromptBound]
	}
	return strings.HasPrefix(strings.TrimLeft(string(raw), " \t\r\n"), subagentPromptPrefix)
}

// sessionDirLocate resolves the session directory of one host session and
// answers the reason there is none: the guards, the layout, and the reason block
// are the shared Grok resolver's (output.go's grokSessionPath), the sibling of
// transcriptLocate and subagentsLocate, so a session read never carries a third
// copy of them.
//
//	grok  ~/.grok/sessions/<url-encoded cwd>/<id>/
//
// — and the other two hosts name that fact as their reason.
func sessionDirLocate(host hostadapter.Host, sessionID string) (string, string) {
	dir, reason := grokSessionDir(host, sessionID)
	if dir == "" {
		return "", reason
	}
	return grokSessionTreeStat(dir, "session tree", "session path")
}

// worktreeCommitBound bounds one git read of the worktree log: a git call that
// hangs is no commit reading, never a hung watch tick.
const worktreeCommitBound = 3 * time.Second

// worktreeRelDir is the plugin's worktree directory under the record root
// (SPEC-016): the tree a routed run's commits land on.
const worktreeRelDir = ".worktrees"

// ticketSlugRE matches a ticket id inside a branch name on a word boundary, so
// feat/CDT-717 never names the run of CDT-7171 (the CDT-805 lesson, the same
// guard the ship reading applies to a commit subject).
func ticketSlugRE(ticket string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^A-Za-z0-9])` + regexp.QuoteMeta(ticket) + `([^A-Za-z0-9]|$)`)
}

// worktreeCommitForTicket reads the newest commit time of the worktree that
// names the run's ticket (SPEC-044 ### CDT-859 AC1 d): the directory under
// $MROOT/.worktrees/ whose slug is the ticket, and a branch of the record
// repository that names it. Every read is a local git call — log and
// for-each-ref read the object database, never the network.
//
// No ticket, an unsafe ticket, no worktree, no matching branch, a git refusal,
// and a timeout all answer false: no commit reading. It is never another run's
// commit (the plan's scope answer 3) — the match runs on the ticket alone.
func (c *Chief) worktreeCommitForTicket(ticket string) (ts, ref string, ok bool) {
	if ticket == "" || !ticketIDRE.MatchString(ticket) {
		return "", "", false
	}
	root, err := c.mroot()
	if err != nil {
		return "", "", false
	}
	if ts, ref, ok := c.worktreeCommitBySlug(root, ticket); ok {
		return ts, ref, true
	}
	return c.worktreeCommitByBranch(root, ticket)
}

// worktreeCommitBySlug reads the newest commit of the run's own worktree: the
// slug that is the ticket, or the slug that opens with it (the ticket-slug shape
// the worktree lib writes). Two worktrees that name the ticket read the
// lexically-first, the same order the worktree list prints.
func (c *Chief) worktreeCommitBySlug(root, ticket string) (ts, ref string, ok bool) {
	entries, err := os.ReadDir(filepath.Join(root, worktreeRelDir))
	if err != nil {
		return "", "", false
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() {
			continue
		}
		if name == ticket || strings.HasPrefix(name, ticket+"-") {
			names = append(names, name)
		}
	}
	for _, name := range names {
		dir := filepath.Join(root, worktreeRelDir, name)
		ctx, cancel := context.WithTimeout(context.Background(), worktreeCommitBound)
		out, err := c.gitRun(ctx, dir, "log", "-1", "--format=%cI%x09%H")
		cancel()
		if err != nil {
			continue
		}
		line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
		stamp, sha, found := strings.Cut(line, "\t")
		rec := releaseStamp(stamp)
		if !found || rec == "" {
			continue
		}
		return rec, "worktree " + name + " " + strings.TrimSpace(sha), true
	}
	return "", "", false
}

// worktreeCommitByBranch reads the newest commit of a branch of the record
// repository that names the ticket — the feat/<ticket> shape a routed run
// commits on after its worktree is released. refs/heads only: a remote-tracking
// ref is the release fold's reading, not the run's work.
func (c *Chief) worktreeCommitByBranch(root, ticket string) (ts, ref string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), worktreeCommitBound)
	out, err := c.gitRun(ctx, root, "for-each-ref",
		"--format=%(refname:short)%x09%(committerdate:iso8601)", "refs/heads")
	cancel()
	if err != nil {
		return "", "", false
	}
	named := ticketSlugRE(ticket)
	var bestTS string
	var bestTime time.Time
	var bestRef string
	for _, line := range strings.Split(out, "\n") {
		name, stamp, found := strings.Cut(strings.TrimSpace(line), "\t")
		if !found || name == "" || stamp == "" {
			continue
		}
		if !named.MatchString(name) {
			continue
		}
		rec := releaseStamp(iso8601Stamp(stamp))
		at, err := journal.ParseTS(rec)
		if err != nil {
			continue
		}
		if bestRef == "" || !at.Before(bestTime) {
			bestTS, bestTime, bestRef = rec, at, "branch "+name
		}
	}
	if bestRef == "" {
		return "", "", false
	}
	return bestTS, bestRef, true
}

// iso8601Stamp is the record's reading of git's --date=iso8601 committer stamp:
// "2026-12-20 21:04:11 +0000" becomes "2026-12-20T21:04:11+00:00", the form
// journal.ParseTS admits. A stamp in no known shape answers itself, and the
// caller's parse refuses it.
func iso8601Stamp(stamp string) string {
	stamp = strings.TrimSpace(stamp)
	date, rest, found := strings.Cut(stamp, " ")
	if !found {
		return stamp
	}
	clock, zone, _ := strings.Cut(rest, " ")
	if len(zone) == 5 {
		zone = zone[:3] + ":" + zone[3:]
	}
	out := date + "T" + clock
	if zone != "" {
		out += zone
	}
	return out
}
