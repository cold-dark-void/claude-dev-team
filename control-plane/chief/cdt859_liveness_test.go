package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-044 ### CDT-859 AC1: chiefd reads a run's liveness from the host session,
// behind one interface, and a session it cannot read answers the explicit
// no-reading result. These fixtures are the Grok session tree the AC names —
// events.jsonl, subagents/*/meta.json, chat_history.jsonl, system_prompt.txt —
// under a fixture home, never the live ~/.grok tree.

// cdt859Clock is one fixed stamp in the record's own form.
func cdt859Stamp(minute int) time.Time {
	return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).Add(
		time.Duration(minute) * time.Minute)
}

// cdt859Session is one fixture Grok session tree, keyed by the fixture home and
// cwd the transcript seams point at.
type cdt859Session struct {
	t         *testing.T
	home, cwd string
	dir, sid  string
}

// cdt859FixSession points the session seams at one fixture home and cwd and
// creates one session directory for the given id.
func cdt859FixSession(t *testing.T, sid string) *cdt859Session {
	t.Helper()
	home := t.TempDir()
	cwd := filepath.Join(home, "repo")
	useTranscriptRoots(t, home, cwd)
	dir := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return &cdt859Session{t: t, home: home, cwd: cwd, dir: dir, sid: sid}
}

// cdt859EventLine is one events.jsonl line in the host's own shape: the stamp,
// the kind, and the outcome a turn-end carries.
func cdt859EventLine(kind, ts, outcome string) string {
	if outcome == "" {
		return fmt.Sprintf(`{"ts":%q,"type":%q}`, ts, kind)
	}
	return fmt.Sprintf(`{"ts":%q,"type":%q,"outcome":%q}`, ts, kind, outcome)
}

// events writes the session's event log.
func (f *cdt859Session) events(lines ...string) {
	writeFile(f.t, filepath.Join(f.dir, "events.jsonl"), strings.Join(lines, "\n")+"\n")
}

// appendEvent appends one line to the session's event log — the newer event that
// ends an idle episode.
func (f *cdt859Session) appendEvent(line string) {
	raw, err := os.ReadFile(filepath.Join(f.dir, "events.jsonl"))
	if err != nil {
		f.t.Fatal(err)
	}
	writeFile(f.t, filepath.Join(f.dir, "events.jsonl"),
		string(raw)+line+"\n")
}

// turnEndedIdle writes the session the idle finding reads: one turn, its tool
// call, and a completed turn end at the given stamp.
func (f *cdt859Session) turnEndedIdle(at time.Time) {
	stamp := journal.FormatTS(at)
	f.events(
		cdt859EventLine(sessionEventTurnStarted, stamp, ""),
		cdt859EventLine(sessionEventToolCompleted, stamp, "ok"),
		cdt859EventLine(sessionEventTurnEnded, stamp, sessionOutcomeCompleted),
	)
}

// prompt writes the session's system prompt.
func (f *cdt859Session) prompt(text string) {
	writeFile(f.t, filepath.Join(f.dir, "system_prompt.txt"), text)
}

// subagent writes one helper agent's meta.json with the given status word.
func (f *cdt859Session) subagent(id, status string) {
	writeFile(f.t, filepath.Join(f.dir, "subagents", id, "meta.json"),
		fmt.Sprintf(`{"subagent_id":%q,"subagent_type":"ic4","status":%q}`, id, status))
}

// chat writes the session's transcript, line for line (raw records, for a
// fixture that names the exact bytes).
func (f *cdt859Session) chat(lines ...string) {
	writeFile(f.t, filepath.Join(f.dir, "chat_history.jsonl"), strings.Join(lines, "\n")+"\n")
}

// chatOutput writes the transcript the way the Grok host writes it: one record
// per call, `type` naming the record and content the session's own text with its
// newlines JSON-escaped — the real chat_history.jsonl shape the banner read
// decodes (SPEC-044 ### CDT-859 AC3b).
func (f *cdt859Session) chatOutput(records ...map[string]any) {
	lines := make([]string, 0, len(records))
	for _, r := range records {
		raw, err := json.Marshal(r)
		if err != nil {
			f.t.Fatal(err)
		}
		lines = append(lines, string(raw))
	}
	f.chat(lines...)
}

// assistantText is one assistant record of the plain-string content form.
func assistantText(text string) map[string]any {
	return map[string]any{"type": "assistant", "content": text,
		"tool_calls": []string{}, "model_id": "grok-test"}
}

// assistantBlocks is one assistant record of the list content form: text blocks
// beside a block that is no session output.
func assistantBlocks(texts ...string) map[string]any {
	blocks := []map[string]any{}
	for i, tx := range texts {
		blocks = append(blocks, map[string]any{"type": "text", "text": tx})
		if i == 0 {
			blocks = append(blocks, map[string]any{"type": "reasoning",
				"text": "thinking about the banner"})
		}
	}
	return map[string]any{"type": "assistant", "content": blocks}
}

// assistantSingleBlock is one assistant record of the single content-block form.
func assistantSingleBlock(text string) map[string]any {
	return map[string]any{"type": "assistant",
		"content": map[string]any{"type": "text", "text": text}}
}

// AC1 (a)+(b)+(c): the Grok session tree is read into one row — the newest
// tracked event with its kind and outcome, the running-subagent answer, and the
// transcript's write time.
func TestCdt859LivenessReadsTheGrokSessionTree(t *testing.T) {
	eng := newEngine(t)
	f := cdt859FixSession(t, "sess-parent")
	turnEnd := cdt859Stamp(0)
	stamp := journal.FormatTS(turnEnd)
	f.prompt("You are a Grok Build teammate working on CDT-859.")
	f.events(
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(turnEnd.Add(-time.Hour)), ""),
		cdt859EventLine(sessionEventToolStarted, stamp, ""),
		cdt859EventLine(sessionEventToolCompleted, stamp, "ok"),
		cdt859EventLine(sessionEventTurnEnded, stamp, sessionOutcomeCompleted),
	)
	f.subagent("sub-done", "completed")
	f.chatOutput(assistantText("done"))
	seedHostedRun(t, eng, "CDT-859", "CDT-859", "grok", f.sid, "the premise")

	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.gitRun = func(_ context.Context, _ string, args ...string) (string, error) {
		return "", fmt.Errorf("test: no git in this fixture")
	}
	live, err := c.sessionLiveness().Liveness(context.Background(), stateOfRun(t, eng, "CDT-859"))
	if err != nil {
		t.Fatalf("Liveness: %v", err)
	}
	if !live.Readable {
		t.Fatalf("readable = false (reason %q): the Grok tree is the wired reader", live.Reason)
	}
	if live.Host != "grok" || live.SessionID != f.sid {
		t.Errorf("row = %s/%s, want grok/%s", live.Host, live.SessionID, f.sid)
	}
	if live.LastEventKind != sessionEventTurnEnded ||
		live.LastEventOutcome != sessionOutcomeCompleted || live.LastEventTS != stamp {
		t.Errorf("last event = %s/%s/%s, want the turn end at %s",
			live.LastEventKind, live.LastEventOutcome, live.LastEventTS, stamp)
	}
	if !live.TurnEnded {
		t.Error("turn_ended = false: a completed turn end is the reading's first answer")
	}
	if live.SubagentRunning {
		t.Error("subagent_running = true: the helper finished")
	}
	if live.SubagentsSource == "" {
		t.Error("no subagent source is named on the row")
	}
	if live.OutputTS == "" {
		t.Error("no transcript write time on the row")
	}
	if live.CommitTS != "" {
		t.Errorf("commit_ts = %q with no worktree to read", live.CommitTS)
	}
}

// AC1: the newest event is the greatest stamp, and a line the reading does not
// track (host bookkeeping) is never the session's newest activity.
func TestCdt859LivenessNewestTrackedEventWins(t *testing.T) {
	eng := newEngine(t)
	f := cdt859FixSession(t, "sess-order")
	early := journal.FormatTS(cdt859Stamp(0))
	late := journal.FormatTS(cdt859Stamp(30))
	f.events(
		cdt859EventLine(sessionEventTurnEnded, late, sessionOutcomeCompleted),
		cdt859EventLine("session_metadata", journal.FormatTS(cdt859Stamp(60)), ""),
		cdt859EventLine(sessionEventTurnStarted, early, ""),
		`{"type":"turn_ended"}`,
	)
	seedHostedRun(t, eng, "CDT-859-ORDER", "CDT-859", "grok", f.sid, "")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	live, err := c.sessionLiveness().Liveness(context.Background(),
		stateOfRun(t, eng, "CDT-859-ORDER"))
	if err != nil {
		t.Fatal(err)
	}
	if live.LastEventKind != sessionEventTurnEnded || live.LastEventTS != late {
		t.Errorf("last event = %s at %s, want the turn end at %s: an untracked line "+
			"and a line with no readable stamp name no activity",
			live.LastEventKind, live.LastEventTS, late)
	}
}

// AC1: a session whose system prompt opens with the subagent preamble never
// stands in for the run's parent session.
func TestCdt859LivenessSubagentSessionNeverStandsIn(t *testing.T) {
	eng := newEngine(t)
	f := cdt859FixSession(t, "sess-helper")
	f.turnEndedIdle(cdt859Stamp(0))
	f.prompt(subagentPromptPrefix + " at a top-tier tech company (FAANG-level).\nMore text.")
	seedHostedRun(t, eng, "CDT-859-HELP", "CDT-859", "grok", f.sid, "")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	live, err := c.sessionLiveness().Liveness(context.Background(),
		stateOfRun(t, eng, "CDT-859-HELP"))
	if err != nil {
		t.Fatal(err)
	}
	if live.Readable || live.TurnEnded {
		t.Errorf("row = %+v, want the no-reading result for a helper session", live)
	}
	if !strings.Contains(live.Reason, "subagent session") {
		t.Errorf("reason = %q, want it to name the subagent session", live.Reason)
	}
	if live.idleTurnAt(cdt859Stamp(60), DefaultIdleTurnBound) {
		t.Error("a helper session raised the idle answer")
	}
}

// AC1: Claude Code and omp answer the explicit no-reading result — never a
// guessed liveness.
func TestCdt859LivenessHasNoReaderForClaudeCodeAndOmp(t *testing.T) {
	eng := newEngine(t)
	for _, tc := range []struct{ runID, command, host string }{
		{"CDT-859-CC", "claude", "claude-code"},
		{"CDT-859-OMP", "omp", "omp"},
	} {
		f := cdt859FixSession(t, "sess-"+tc.runID)
		f.turnEndedIdle(cdt859Stamp(0))
		seedHostedRun(t, eng, tc.runID, "CDT-859", tc.command, f.sid, "")
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

		live, err := c.sessionLiveness().Liveness(context.Background(),
			stateOfRun(t, eng, tc.runID))
		if err != nil {
			t.Fatalf("%s: Liveness: %v", tc.runID, err)
		}
		if live.Readable || live.TurnEnded || live.SubagentRunning {
			t.Errorf("%s: row = %+v, want every answer closed for host %s",
				tc.runID, live, tc.host)
		}
		if !strings.Contains(live.Reason, tc.host) {
			t.Errorf("%s: reason = %q, want it to name the host", tc.runID, live.Reason)
		}
		if live.Host != tc.host {
			t.Errorf("%s: host = %q, want %s", tc.runID, live.Host, tc.host)
		}
	}
}

// AC1: a missing, unreadable, or unsafe session tree answers no reading, never an
// error and never a false idle.
func TestCdt859LivenessUnreadableTreeIsNoReadingNoError(t *testing.T) {
	cases := []struct {
		name   string
		sid    string
		mangle func(t *testing.T, f *cdt859Session)
		wantIn string
	}{
		{
			name: "no session tree",
			sid:  "sess-gone",
			mangle: func(t *testing.T, f *cdt859Session) {
				if err := os.RemoveAll(f.dir); err != nil {
					t.Fatal(err)
				}
			},
			wantIn: "no session tree",
		},
		{
			name:   "events log is not a file",
			sid:    "sess-dir",
			mangle: func(t *testing.T, f *cdt859Session) { writeFileEventsDir(t, f) },
			wantIn: "unreadable",
		},
		{
			name:   "session id is not a path segment",
			sid:    "../escape",
			mangle: func(t *testing.T, f *cdt859Session) {},
			wantIn: "not a usable path segment",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			f := cdt859FixSession(t, tc.sid)
			f.turnEndedIdle(cdt859Stamp(0))
			tc.mangle(t, f)
			seedHostedRun(t, eng, "CDT-859-TREE", "CDT-859", "grok", tc.sid, "")
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

			live, err := c.sessionLiveness().Liveness(context.Background(),
				stateOfRun(t, eng, "CDT-859-TREE"))
			if err != nil {
				t.Fatalf("Liveness returned an error: %v", err)
			}
			if live.Readable || live.TurnEnded {
				t.Errorf("row = %+v, want the no-reading result", live)
			}
			if !strings.Contains(live.Reason, tc.wantIn) {
				t.Errorf("reason = %q, want it to name %q", live.Reason, tc.wantIn)
			}
			if live.idleTurnAt(cdt859Stamp(600), DefaultIdleTurnBound) {
				t.Error("an unreadable tree raised the idle answer")
			}
		})
	}
}

// writeFileEventsDir makes the session's events path a directory — the shape a
// read that cannot read is.
func writeFileEventsDir(t *testing.T, f *cdt859Session) {
	t.Helper()
	path := filepath.Join(f.dir, "events.jsonl")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// A run whose journal names no session id answers the no-reading result the same
// way the output tail does.
func TestCdt859LivenessNoSessionIDIsNoReading(t *testing.T) {
	eng := newEngine(t)
	cdt859FixSession(t, "sess-unused")
	seedHostedRun(t, eng, "CDT-859-NOSESS", "CDT-859", "grok", "", "")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	live, err := c.sessionLiveness().Liveness(context.Background(),
		stateOfRun(t, eng, "CDT-859-NOSESS"))
	if err != nil {
		t.Fatal(err)
	}
	if live.Readable || !strings.Contains(live.Reason, "no host session id") {
		t.Errorf("row = %+v, want the no-session-id answer", live)
	}
}

// AC1 (d): the worktree commit reading names the run's own ticket — the worktree
// slug first, then a branch that names it — and never another run's commit.
func TestCdt859WorktreeCommitReadingNamesTheRunTicket(t *testing.T) {
	commit := "2026-12-20T11:00:00+00:00"
	cases := []struct {
		name    string
		slugDir string
		heads   string
		wantRef string
		wantNo  bool
	}{
		{
			name:    "the run's worktree slug",
			slugDir: "CDT-859",
			wantRef: "worktree CDT-859 abc1234567890",
		},
		{
			name:    "the ticket-slug worktree",
			slugDir: "CDT-859-idle-turn-finding",
			wantRef: "worktree CDT-859-idle-turn-finding abc1234567890",
		},
		{
			name:  "a branch that names the ticket",
			heads: "feat/CDT-859\t" + commit + "\nfeat/CDT-8590\t2026-12-19 09:00:00 +0000\n",
			// The decoy branch is the newest and names CDT-8590: the word
			// boundary keeps it off the run's row.
			wantRef: "branch feat/CDT-859",
		},
		{
			name:   "no worktree and no branch names the ticket",
			heads:  "feat/CDT-8590\t" + commit + "\n",
			wantNo: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			f := cdt859FixSession(t, "sess-commit")
			f.turnEndedIdle(cdt859Stamp(0))
			seedHostedRun(t, eng, "CDT-859", "CDT-859", "grok", f.sid, "")
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			if tc.slugDir != "" {
				if err := os.MkdirAll(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
					worktreeRelDir, tc.slugDir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			c.gitRun = func(_ context.Context, root string, args ...string) (string, error) {
				switch {
				case len(args) > 0 && args[0] == "log" && strings.Contains(root, worktreeRelDir):
					return commit + "\tabc1234567890\n", nil
				case len(args) > 0 && args[0] == "for-each-ref":
					if tc.heads == "" {
						return "", fmt.Errorf("test: no heads")
					}
					return tc.heads, nil
				}
				return "", fmt.Errorf("test: no git for %v", args)
			}

			live, err := c.sessionLiveness().Liveness(context.Background(),
				stateOfRun(t, eng, "CDT-859"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantNo {
				if live.CommitTS != "" || live.CommitRef != "" {
					t.Errorf("commit = %q/%q, want no commit reading: never another run's commit",
						live.CommitTS, live.CommitRef)
				}
				return
			}
			if live.CommitRef != tc.wantRef {
				t.Errorf("commit_ref = %q, want %q", live.CommitRef, tc.wantRef)
			}
			if live.CommitTS == "" {
				t.Error("no commit time on the row")
			}
		})
	}
}

// The directory guard the session tree and the helper-agent tree share (SPEC-003
// copy-extract, the CDT-859 re-review): one stat, one set of arms, and each read
// answers with its own nouns.
func TestTheSharedSessionTreeGuardNamesEachReadsOwnNouns(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "tree")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "absent")

	if got, reason := grokSessionTreeStat(dir, "session tree", "session path"); got != dir || reason != "" {
		t.Errorf("standing tree = (%q, %q), want the path and no reason", got, reason)
	}
	if _, reason := grokSessionTreeStat(missing, "session tree", "session path"); !strings.Contains(reason, "no session tree at "+missing) {
		t.Errorf("missing tree reason = %q, want the session tree's own words", reason)
	}
	if _, reason := grokSessionTreeStat(missing, "subagent tree", "subagent path"); !strings.Contains(reason, "no subagent tree at "+missing) {
		t.Errorf("missing tree reason = %q, want the subagent tree's own words", reason)
	}
	if _, reason := grokSessionTreeStat(file, "session tree", "session path"); !strings.Contains(reason, "the session path "+file+" is not a directory") {
		t.Errorf("non-directory reason = %q, want the session path's own words", reason)
	}
	if _, reason := grokSessionTreeStat(file, "subagent tree", "subagent path"); !strings.Contains(reason, "the subagent path "+file+" is not a directory") {
		t.Errorf("non-directory reason = %q, want the subagent path's own words", reason)
	}
}
