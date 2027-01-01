package chief

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// MUST/CDT-967 AC2/AC5: a failed correction on a session with structured live
// progress does not suspend, restart, or halt the runner while that turn works.
func TestCDT967WorkingTurnSkipsCorrectionRestart(t *testing.T) {
	const runID = "grok-cdt-967-working-turn"
	h := cdt958NewRestartHarness(t, runID, true)
	home, err := outputRoots.home()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		t.Fatal(err)
	}
	h.seam.A.SessionRoots = sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd}
	dir := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), h.beforeSession)
	now := time.Now().UTC()
	writeFile(t, filepath.Join(dir, "events.jsonl"), strings.Join([]string{
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(now.Add(-time.Minute)), ""),
		cdt859EventLine(sessionEventToolStarted, journal.FormatTS(now), ""),
	}, "\n")+"\n")
	writeFile(t, filepath.Join(dir, sessionUpdatesFile),
		`{"sessionUpdate":"tool_call","toolCallId":"cdt-967-tool"}`+"\n")
	writeFile(t, filepath.Join(dir, "subagents", "helper", "meta.json"),
		`{"subagent_id":"helper","status":"running"}`+"\n")

	cdt963SeedFailedCorrection(t, h, "QUEUED-CORRECTION-967 working turn", "no host answer within 5m0s: request id was never answered")
	if err := h.c.ScanCorrectionRestarts(context.Background()); err != nil {
		t.Fatalf("ScanCorrectionRestarts on a working turn: %v", err)
	}
	if got := cdt860SpawnCount(t, h.files); got != 1 {
		t.Fatalf("runner spawns while the turn works = %d, want no restart", got)
	}
	st := stateOfRun(t, h.eng, runID)
	if len(st.Halts) != 0 || h.restartRows(t) != 0 {
		t.Fatalf("working turn journaled a halt or restart: halts=%+v repairs=%+v", st.Halts, st.Repairs)
	}
}

// MUST/CDT-967 AC2/AC5: once the structured event tail ends the turn, the
// existing same-session restart path runs once and the replacement delivers
// the correction.
func TestCDT967EndedTurnAllowsCorrectionRestart(t *testing.T) {
	const runID = "grok-cdt-967-ended-turn-restart"
	h := cdt958NewRestartHarness(t, runID, true)
	home, err := outputRoots.home()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		t.Fatal(err)
	}
	h.seam.A.SessionRoots = sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd}
	dir := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), h.beforeSession)
	now := time.Now().UTC()
	writeFile(t, filepath.Join(dir, "events.jsonl"), strings.Join([]string{
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(now.Add(-2*time.Minute)), ""),
		cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(now), "completed"),
	}, "\n")+"\n")
	writeFile(t, filepath.Join(dir, sessionUpdatesFile), "")

	const message = "QUEUED-CORRECTION-958 ended turn 967"
	cdt963SeedFailedCorrection(t, h, message, "no host answer within 5m0s: request id was never answered")
	if err := h.c.ScanCorrectionRestarts(context.Background()); err != nil {
		t.Fatalf("ScanCorrectionRestarts after turn_ended: %v", err)
	}
	cdt860AwaitPhase(t, h.files, 2)
	got := cdt855WaitCorrections(t, h.srv, h.runID, 2, CorrectionInjected)
	if !strings.Contains(got[1].Message, message) {
		t.Fatalf("replacement correction = %+v, want %q", got[1], message)
	}
	if n := h.restartRows(t); n != 1 {
		t.Fatalf("restart rows after turn_ended = %d, want one", n)
	}
	if n := cdt860SpawnCount(t, h.files); n != 2 {
		t.Fatalf("runner spawns after turn_ended = %d, want one restart", n)
	}
}

// MUST/CDT-967 AC5: the helper status alone is enough to hold the restart;
// no tool or update signal is needed beside the non-working event tail.
func TestCDT967SubagentOnlySignalSkipsCorrectionRestart(t *testing.T) {
	const runID = "grok-cdt-967-subagent-only"
	h := cdt958NewRestartHarness(t, runID, true)
	home, err := outputRoots.home()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		t.Fatal(err)
	}
	h.seam.A.SessionRoots = sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd}
	dir := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), h.beforeSession)
	writeFile(t, filepath.Join(dir, "events.jsonl"),
		cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(time.Now().UTC()), "completed")+"\n")
	writeFile(t, filepath.Join(dir, sessionUpdatesFile), "")
	writeFile(t, filepath.Join(dir, "subagents", "helper", "meta.json"),
		`{"subagent_id":"helper","status":"running"}`+"\n")

	cdt963SeedFailedCorrection(t, h, "QUEUED-CORRECTION-967 subagent only", "no host answer within 5m0s: request id was never answered")
	if err := h.c.ScanCorrectionRestarts(context.Background()); err != nil {
		t.Fatalf("ScanCorrectionRestarts on subagent-only signal: %v", err)
	}
	if got := cdt860SpawnCount(t, h.files); got != 1 {
		t.Fatalf("runner spawns with only a running helper = %d, want no restart", got)
	}
	if h.restartRows(t) != 0 || len(stateOfRun(t, h.eng, runID).Halts) != 0 {
		t.Fatalf("subagent-only signal journaled a restart or halt")
	}
}
