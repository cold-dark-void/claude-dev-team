package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-044 ### CDT-859 AC3: on an idle turn the finished-workflow check runs
// first, and a run whose workflow finished closes through the node agent's close
// order with the shipped or the banner signal. The Chief-side pins drive the
// reading and the close seam; control-plane/agent/cdt859_finished_test.go runs
// the close order itself against a real lease, queue, and host process.
//
// Every release read is offline: the origin/master log the ticket's commit rides
// in, and the local tag namespace `refs/tags/` peeled to a commit (SPEC-063
// ### CDT-906 AC3). The pins assert the git calls, so a network `ls-remote` on
// the watch cadence is a failed test.

// cdt859CloseCall is one close the Chief asked the node agent for.
type cdt859CloseCall struct {
	runID string
	res   agent.FinishedSignal
}

// cdt859Closer is the FinishRun seam: it records what it was asked for and can
// refuse.
type cdt859Closer struct {
	mu     sync.Mutex
	calls  []cdt859CloseCall
	refuse error
}

func (f *cdt859Closer) CompleteFinished(_ context.Context, runID string,
	res agent.FinishedSignal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cdt859CloseCall{runID: runID, res: res})
	return f.refuse
}

func (f *cdt859Closer) recorded() []cdt859CloseCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cdt859CloseCall(nil), f.calls...)
}

// cdt859Git runs one git command in a fixture directory and fails the test on a
// refusal.
func cdt859Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=chief-test", "GIT_AUTHOR_EMAIL=chief@test",
		"GIT_COMMITTER_NAME=chief-test", "GIT_COMMITTER_EMAIL=chief@test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// cdt859OriginRepo makes the record root a repository whose origin/master carries
// one commit with the given subject, and stands the remote-tracking tag for
// version at that commit when version is not empty. Every ref is written with
// update-ref: the fixture builds the remote-tracking namespace the release fetch
// would leave behind, with no network and no remote.
func cdt859OriginRepo(t *testing.T, subject, version string) string {
	t.Helper()
	root := os.Getenv("DEVTEAM_MROOT")
	cdt859Git(t, root, "init", "-q", "-b", "master")
	cdt859Git(t, root, "commit", "-q", "--allow-empty", "-m", subject)
	sha := cdt859Git(t, root, "rev-parse", "HEAD")
	cdt859Git(t, root, "update-ref", "refs/remotes/origin/master", sha)
	if version != "" {
		cdt859Git(t, root, "update-ref", releaseTagRefPrefix+tagVersion(version), sha)
	}
	return sha
}

// cdt859ShipCard writes the ticket's ledger with one ship-choice card. The
// decided_by word is the caller's: "auto" is the autopilot's own ruling, which
// the CDT-854 link law leaves standing without a journal link.
func cdt859ShipCard(t *testing.T, ticket, runID, decision, decidedBy, ts string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "autopilot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := testutil.CardLine(testutil.Card{
		TS:         ts,
		RunID:      runID,
		TicketID:   ticket,
		Gate:       "ship-choice",
		Decision:   decision,
		DecidedBy:  decidedBy,
		Bump:       json.RawMessage(`"patch"`),
		Confidence: 90,
		Rationale:  "the driver ruled: merge",
		Budget: testutil.Budget{
			Iteration:     json.RawMessage("1"),
			IterationCap:  json.RawMessage("25"),
			WallClockS:    json.RawMessage("10"),
			WallClockCapS: json.RawMessage("2700"),
		},
		CorrectionSeq: json.RawMessage("null"),
	})
	path := filepath.Join(dir, ticket+".jsonl")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, (line+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cdt859RecordGit wraps the real git runner and records every call, so a pin can
// name the refs the reading read and prove no network call joined them.
func cdt859RecordGit(c *Chief) *[]string {
	calls := &[]string{}
	real := gitOutput
	c.gitRun = func(ctx context.Context, root string, args ...string) (string, error) {
		*calls = append(*calls, strings.Join(args, " "))
		return real(ctx, root, args...)
	}
	return calls
}

// assertOfflineGit proves the release read is the remote-tracking namespace and
// nothing on the network.
func assertOfflineGit(t *testing.T, calls []string) {
	t.Helper()
	joined := strings.Join(calls, "\n")
	for _, banned := range []string{"ls-remote", "fetch", "pull", "push"} {
		if strings.Contains(joined, banned) {
			t.Errorf("the release read ran %q on the watch cadence:\n%s", banned, joined)
		}
	}
	if !strings.Contains(joined, originMasterRefPath) {
		t.Errorf("no git call read %s:\n%s", originMasterRefPath, joined)
	}
	if !strings.Contains(joined, "rev-parse") ||
		!strings.Contains(joined, releaseTagRefPrefix+"v2.10.11") {
		t.Errorf("no git call resolved the local release tag:\n%s", joined)
	}
}

// AC3(a): a shipped ticket closes the idle run — the ledger's merge card plus the
// release tag on origin — with signal "shipped" and the matched evidence.
func TestIdleTurnClosesAShippedRun(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
		journal.FormatTS(turnEnd.Add(-time.Minute)))
	sha := cdt859OriginRepo(t, "feat: v2.10.11 — idle turn finding (CDT-859)", "v2.10.11")

	closer := &cdt859Closer{}
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	calls := cdt859RecordGit(c)
	c.FinishRun = closer.CompleteFinished

	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 {
		t.Fatalf("findings = %+v, want the one idle run", found)
	}
	if found[0].Finished != agent.SignalShipped {
		t.Fatalf("finished = %q (err %q), want %s", found[0].Finished,
			found[0].FinishError, agent.SignalShipped)
	}
	callsOf := closer.recorded()
	if len(callsOf) != 1 {
		t.Fatalf("close calls = %d, want one", len(callsOf))
	}
	res := callsOf[0].res
	if res.Signal != agent.SignalShipped {
		t.Errorf("signal = %q, want shipped", res.Signal)
	}
	if res.Commit != sha {
		t.Errorf("commit = %q, want the origin/master commit %s", res.Commit, sha)
	}
	for _, want := range []string{"ship-choice decision=merge", "v2.10.11",
		releaseTagRefPrefix + "v2.10.11", "CDT-859"} {
		if !strings.Contains(res.Matched, want) {
			t.Errorf("evidence %q names no %s", res.Matched, want)
		}
	}
	assertOfflineGit(t, *calls)

	// The finding stands beside the close: one row, and no halt row.
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 1 {
		t.Errorf("idle_turn rows = %d, want one", len(rows))
	}
	if st := stateOfRun(t, eng, "CDT-859"); st.Halt != nil {
		t.Errorf("halt = %+v, want none: a finished run completes", st.Halt)
	}
}

// AC3(b): the run's own completion banner closes the idle run with signal
// "banner". The transcript is the real Grok shape — JSON records whose content
// carries the session's text with its newlines escaped, in the plain-string form
// and in the text-block form — so the banner is never a line of the file and the
// read decodes it (the CDT-859 review: a raw-line scan matches no real session).
func TestIdleTurnClosesABannerRun(t *testing.T) {
	cases := []struct {
		name   string
		record map[string]any
	}{
		{
			name: "the string content form, mid-record",
			record: assistantText("wrapping up the ticket\n" +
				"Orchestration complete for CDT-859\nCommitted and pushed."),
		},
		{
			name: "the text-block content form",
			record: assistantBlocks("wrapping up the ticket",
				"summary line\nOrchestration complete for CDT-859"),
		},
		{
			name:   "the single content-block form",
			record: assistantSingleBlock("summary line\nOrchestration complete for CDT-859"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			turnEnd := cdt859Stamp(0)
			f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
			f.chatOutput(tc.record)

			closer := &cdt859Closer{}
			c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
			c.FinishRun = closer.CompleteFinished

			found, err := c.ScanIdleTurns(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(found) != 1 || found[0].Finished != agent.SignalBanner {
				t.Fatalf("findings = %+v, want the banner close", found)
			}
			calls := closer.recorded()
			if len(calls) != 1 {
				t.Fatalf("close calls = %d, want one", len(calls))
			}
			if calls[0].res.Signal != agent.SignalBanner {
				t.Errorf("signal = %q, want banner", calls[0].res.Signal)
			}
			if !strings.Contains(calls[0].res.Matched, "Orchestration complete for CDT-859") {
				t.Errorf("evidence = %q, want the matched banner line", calls[0].res.Matched)
			}
			if calls[0].res.Commit != "" {
				t.Errorf("commit = %q, want none: the banner matched no release",
					calls[0].res.Commit)
			}
		})
	}
}

// AC3's negative guards: each of these raises the finding and completes nothing.
func TestIdleTurnFinishedGuardsCloseNothing(t *testing.T) {
	turnEnd := cdt859Stamp(0)
	late := turnEnd.Add(DefaultIdleTurnBound + time.Minute)

	t.Run("a ledger ending in another verdict", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
			journal.FormatTS(turnEnd.Add(-3*time.Minute)))
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionPR, "auto",
			journal.FormatTS(turnEnd.Add(-time.Minute)))
		cdt859OriginRepo(t, "feat: v2.10.11 — idle turn finding (CDT-859)", "v2.10.11")
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a merge card with no release tag on origin", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
			journal.FormatTS(turnEnd.Add(-time.Minute)))
		cdt859OriginRepo(t, "feat: v2.10.11 — idle turn finding (CDT-859)", "")
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a tag whose release names no commit for the ticket", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
			journal.FormatTS(turnEnd.Add(-time.Minute)))
		// The release that stands names the neighbouring ticket (CDT-860).
		cdt859OriginRepo(t, "feat: v2.10.11 — nudge and retry (CDT-860)", "v2.10.11")
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a release commit that names no version", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
			journal.FormatTS(turnEnd.Add(-time.Minute)))
		cdt859OriginRepo(t, "fix: the idle turn finding (CDT-859)", "")
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a banner for another ticket", func(t *testing.T) {
		eng := newEngine(t)
		f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		f.chatOutput(assistantText("Orchestration complete for CDT-858"))
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a banner line that is quoted, not the line", func(t *testing.T) {
		eng := newEngine(t)
		f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		f.chatOutput(assistantText(`The run printed "Orchestration complete for CDT-859" ` +
			`and stopped.`))
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a banner line in a record that is no session output", func(t *testing.T) {
		eng := newEngine(t)
		f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		f.chatOutput(map[string]any{"type": "user",
			"content": "Orchestration complete for CDT-859"})
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("no ledger, no banner, no repository", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("a run with no ticket", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-CDT-859")
		f.turnEndedIdle(turnEnd)
		f.chatOutput(assistantText("Orchestration complete for CDT-859"))
		seedHostedRun(t, eng, "CDT-859", "", "grok", f.sid, "")
		assertNoClose(t, eng, turnEnd, late)
	})
}

// assertNoClose proves the AC3 negative guard on one fixture: the finding lands,
// the close is never asked for, and the run keeps running with no halt row.
func assertNoClose(t *testing.T, eng *journal.Engine, turnEnd, now time.Time) {
	t.Helper()
	closer := &cdt859Closer{}
	c := idleChief(t, eng, now)
	// The release read stands in the guard fixtures: each guard fails on its own
	// signal, with the git read answering for real.
	cdt859RecordGit(c)
	c.FinishRun = closer.CompleteFinished

	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatalf("ScanIdleTurns: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("findings = %+v, want the finding alone", found)
	}
	if found[0].Finished != "" {
		t.Errorf("finished = %q, want nothing closed", found[0].Finished)
	}
	if got := closer.recorded(); len(got) != 0 {
		t.Errorf("close calls = %+v, want none", got)
	}
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 1 {
		t.Errorf("idle_turn rows = %d, want the finding journaled", len(rows))
	}
	if st := stateOfRun(t, eng, "CDT-859"); st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want the run to stay running", st.Name())
	}
}

// AC3: a Chief with no node agent close — and a close the agent refuses — raise
// the finding only. A refusal never halts.
func TestIdleTurnCloseRefusalRaisesTheFindingOnly(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	f.chatOutput(assistantText("Some prose.\nOrchestration complete for CDT-859"))

	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	c.FinishRun = nil
	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Finished != "" || found[0].FinishError == "" {
		t.Fatalf("findings = %+v, want the finding with the named absence of a close", found)
	}

	closer := &cdt859Closer{refuse: fmt.Errorf("the record refused the close")}
	c.FinishRun = closer.CompleteFinished
	found, err = c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Finished != "" {
		t.Fatalf("findings = %+v, want a refused close", found)
	}
	if !strings.Contains(found[0].FinishError, "refused") {
		t.Errorf("finish_error = %q, want the refusal named", found[0].FinishError)
	}
	if st := stateOfRun(t, eng, "CDT-859"); st.Status != journal.StatusRunning ||
		st.Halt != nil {
		t.Errorf("state = %s halt = %+v, want running with no halt row", st.Name(), st.Halt)
	}
}

// The checks reading carries the finding of a run the close is asked for, so the
// page names the run the same tick the close is requested.
func TestIdleTurnServesTheFlagBesideTheClose(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	f.chatOutput(assistantText("Orchestration complete for CDT-859"))
	closer := &cdt859Closer{}
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	c.FinishRun = closer.CompleteFinished
	if _, err := c.ScanIdleTurns(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	if body := string(get(t, srv, "/v1/checks")); !strings.Contains(body, `"idle_turn":true`) {
		t.Errorf("GET /v1/checks lost the flag on the tick it closed the run: %s", body)
	}
}
