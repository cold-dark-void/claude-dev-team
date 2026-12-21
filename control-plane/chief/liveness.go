package chief

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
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
	sessionEventTurnStarted   = "turn_started"
	sessionEventToolStarted   = "tool_started"
	sessionEventToolCompleted = "tool_completed"
	sessionEventTurnEnded     = "turn_ended"
	// sessionOutcomeCompleted is the turn-end outcome that names a turn that
	// ended clean: a cancelled or failed turn is a session the host stopped,
	// not one that finished its work.
	sessionOutcomeCompleted = "completed"
	// subagentStatusRunning is the meta.json status word of a helper agent the
	// host session is still waiting on.
	subagentStatusRunning = "running"
)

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
	// TurnEnded is the scan's first answer: the newest event is a turn end with
	// the completed outcome.
	TurnEnded bool `json:"turn_ended"`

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

// idleTurnAt reports whether the reading is the idle turn the scan raises: the
// newest session event is a completed turn end, no helper agent is running, and
// bound has passed since that turn-end stamp (SPEC-044 ### CDT-859 AC2). An
// unreadable tree, an unparseable stamp, and a turn that ended inside the bound
// all answer false.
func (l Liveness) idleTurnAt(now time.Time, bound time.Duration) bool {
	if !l.Readable || !l.TurnEnded || l.SubagentRunning || l.LastEventTS == "" {
		return false
	}
	ts, err := journal.ParseTS(l.LastEventTS)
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
// start record and the session id from its journaled agent.session rows — the
// same folds the output tail takes — and the four sources are read off the
// session directory those two resolve.
func (g grokLiveness) Liveness(ctx context.Context, st *journal.State) (Liveness, error) {
	if st == nil {
		return noLiveness("", "", "the reading names no run"), nil
	}
	events, err := g.c.eng.Events(ctx, st.RunID)
	if err != nil {
		return Liveness{}, err
	}
	host, _, _ := detailFold(events)
	sessionID := SessionIDFromEvents(events)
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

	l := Liveness{Host: string(host), SessionID: sessionID}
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

	// A session with no subagents directory is a session with no helper running
	// — the reading's own ground, not a failure, so no reason is named.
	if dir, _ := subagentsLocate(host, sessionID); dir != "" {
		l.SubagentsSource = dir
		l.SubagentRunning = anySubagentRunning(dir)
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

// sessionEventLine is one line of the session's events.jsonl: the host's own
// keys for the stamp, the event kind, and the outcome a turn-end carries.
// Every other key is data this reading never takes.
type sessionEventLine struct {
	TS      string `json:"ts"`
	Type    string `json:"type"`
	Outcome string `json:"outcome"`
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

// anySubagentRunning reports whether one helper agent's meta row still says
// running. A subagent tree this read cannot read answers running: the guard is
// AC4's live-helper guard, and an unreadable tree is no proof the session is
// idle, so the reading fails closed and raises no finding on it.
func anySubagentRunning(dir string) bool {
	rows, _, _, err := readSubagents(dir)
	if err != nil {
		return true
	}
	for _, r := range rows {
		if strings.EqualFold(strings.TrimSpace(r.State), subagentStatusRunning) {
			return true
		}
	}
	return false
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
