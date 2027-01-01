package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

type cdt967WorkingSink struct {
	sessionID string
	working   bool
	named     bool
	toolTS    string
	idle      bool
	idleName  bool
	answers   map[int][2]string
	witnesses map[int]string
	stopFrame string
}

func (s *cdt967WorkingSink) Write(p []byte) (int, error) { return len(p), nil }
func (s *cdt967WorkingSink) SessionID() string           { return s.sessionID }
func (s *cdt967WorkingSink) WorkingTurn() (bool, bool)   { return s.working, s.named }
func (s *cdt967WorkingSink) ToolBoundary() (string, bool) {
	return s.toolTS, s.named
}
func (s *cdt967WorkingSink) Idle() (bool, bool) {
	if !s.idleName {
		return false, false
	}
	return s.idle, true
}
func (s *cdt967WorkingSink) SteerAnswer(id int) (string, string) {
	return s.answers[id][0], s.answers[id][1]
}
func (s *cdt967WorkingSink) SteerWitness(id int) (string, int) {
	stamp := s.witnesses[id]
	if stamp == "" {
		return "", 0
	}
	return stamp, id
}
func (s *cdt967WorkingSink) CapturedToolStop(string) (string, bool) {
	return s.stopFrame, s.stopFrame != ""
}
func (s *cdt967WorkingSink) NoteToolStopSent() { s.stopFrame = "" }

// MUST/CDT-967 AC1/AC5: a ten-minute working turn holds the minute-one
// correction past the answer bound and delivers it after the turn ends through
// either the host answer or the session's own witness.
func TestCDT967WrittenCorrectionHoldsAnswerBoundDuringWorkingTurn(t *testing.T) {
	for _, mode := range []string{"answer", "witness"} {
		t.Run(mode, func(t *testing.T) {
			const runID = "CDT-967-AGENT-WRITTEN"
			eng, m, a, token := cdt874C4OpenRun(t, runID)
			ctx := context.Background()
			base := time.Now().UTC().Truncate(time.Second)
			clock := base
			a.Now = func() time.Time { return clock }
			m.Now = a.Now
			a.SteerAnswerWait = 5 * time.Minute
			sink := &cdt967WorkingSink{sessionID: "sess-967", working: true, named: true,
				answers: map[int][2]string{}, witnesses: map[int]string{}}
			a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
			clock = base.Add(time.Minute)
			seq, _, err := m.Intent(ctx, a.owner(), *token, "agent:steer:"+runID+"#1", EffectSteer,
				map[string]any{"message": acpPromptFrame(7, "sess-967", "hold this correction")})
			if err != nil {
				t.Fatal(err)
			}
			proc := &cdt874C4Proc{done: make(chan error)}
			var sd steerDelivery
			sd.noteSteerWrite(seq, 7, true, base.Add(time.Minute))
			clock = base.Add(6 * time.Minute)
			if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
				t.Fatalf("deliverSteers = (%v, %v), want (false, nil)", done, err)
			}
			if e := steerPair(t, eng, runID, 1); !e.Pending() {
				t.Fatalf("working turn closed the correction at the answer bound: %s", e.Outcome)
			}

			sink.working = false
			if mode == "answer" {
				sink.answers[7] = [2]string{journal.FormatTS(base.Add(11 * time.Minute)), ""}
			} else {
				sink.witnesses[7] = journal.FormatTS(base.Add(11 * time.Minute))
			}
			clock = base.Add(11 * time.Minute)
			if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
				t.Fatalf("deliverSteers after turn end = (%v, %v)", done, err)
			}
			out := decodeSteerOutcome(t, steerPair(t, eng, runID, 1))
			if out.Delivered == nil || !*out.Delivered {
				t.Fatalf("correction after turn end = %+v, want delivered:true", out)
			}
			st := state(t, eng, runID)
			if st.IsSuspended() || len(st.Halts) != 0 || len(st.Repairs) != 0 || len(proc.got()) != 0 {
				t.Fatalf("working-turn episode wrote lifecycle rows or a cancel: state=%s halts=%+v repairs=%+v frames=%q",
					st.Name(), st.Halts, st.Repairs, proc.got())
			}
		})
	}
}

// MUST/CDT-967 AC1/AC2: an unnamed capture falls back to the session tree,
// and a turn_started-only turn still holds its correction at the ten-minute
// answer bound instead of expiring with the five-minute steer wait.
func TestCDT967SessionTreeWorkingTurnHoldsAnswerBoundForTenMinutes(t *testing.T) {
	const runID = "CDT-967-SESSION-TREE-TEN-MINUTE"
	const sessionID = "sess-967-session-tree-ten-minute"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	clock := base
	a.Now = func() time.Time { return clock }
	m.Now = a.Now
	a.SteerAnswerWait = 5 * time.Minute
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	a.SessionRoots = roots
	dir := cdt967TestSessionDir(t, roots, sessionID)
	event := fmt.Sprintf(`{"ts":%q,"type":"turn_started"}`, journal.FormatTS(base))
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(event+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sink := &cdt967WorkingSink{sessionID: sessionID, named: false,
		answers: map[int][2]string{}, witnesses: map[int]string{}}
	a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
	clock = base.Add(time.Minute)
	seq, _, err := m.Intent(ctx, a.owner(), *token, "agent:steer:"+runID+"#1", EffectSteer,
		map[string]any{"message": acpPromptFrame(10, sessionID, "hold this session-tree correction")})
	if err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	sd.noteSteerWrite(seq, 10, true, clock)
	clock = base.Add(10 * time.Minute)
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers at ten minutes = (%v, %v), want (false, nil)", done, err)
	}
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("session-tree working turn closed the correction at the answer bound: %s", e.Outcome)
	}
	if got := proc.got(); len(got) != 0 {
		t.Fatalf("working session-tree turn wrote or cancelled frames: %q", got)
	}
	st := state(t, eng, runID)
	if st.IsSuspended() || len(st.Halts) != 0 || len(st.Repairs) != 0 {
		t.Fatalf("working session-tree turn wrote lifecycle rows: state=%s halts=%+v repairs=%+v",
			st.Name(), st.Halts, st.Repairs)
	}
}

func TestCDT967ShimExitCarriesCodeAndStderrTail(t *testing.T) {
	fs := newFakeShim(t, runningStatus(4242))
	p, err := newShimProcess(fs, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	fs.writeStream(t, shim.OpStderr, "fatal replacement runner\n")
	fs.mu.Lock()
	for _, conn := range fs.servers {
		_ = conn.Close()
	}
	fs.mu.Unlock()
	fs.exit <- shim.ExitEvent{Event: "exit", Code: 23}
	select {
	case exitErr := <-p.Done():
		if exitErr == nil || !strings.Contains(exitErr.Error(), "23") ||
			!strings.Contains(exitErr.Error(), "fatal replacement runner") {
			t.Fatalf("shim exit error = %v, want exit code and bounded stderr tail", exitErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shim exit did not arrive")
	}
}

// MUST/CDT-967 AC1/AC5: the queue bound and a tool boundary both hold while
// the session works; the correction is written and answered after turn end.
func TestCDT967QueuedCorrectionHoldsQueueBoundDuringWorkingTurn(t *testing.T) {
	const runID = "CDT-967-AGENT-QUEUED"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	clock := base
	a.Now = func() time.Time { return clock }
	m.Now = a.Now
	a.SteerQueueWait = time.Minute
	sink := &cdt967WorkingSink{sessionID: "sess-967", working: true, named: true,
		toolTS: journal.FormatTS(base.Add(30 * time.Second)), answers: map[int][2]string{}}
	a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
	frame := acpPromptFrame(8, "sess-967", "hold this queued correction")
	if _, _, err := m.Intent(ctx, a.owner(), *token, "agent:steer:"+runID+"#1", EffectSteer,
		map[string]any{"message": frame}); err != nil {
		t.Fatal(err)
	}
	if err := appendSteerLine(runID, 1, frame); err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	clock = base.Add(2 * time.Minute)
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v, %v), want (false, nil)", done, err)
	}
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("working turn closed the queued correction at the queue bound: %s", e.Outcome)
	}
	if got := proc.got(); len(got) != 0 {
		t.Fatalf("working turn wrote the queued correction at a tool boundary: %q", got)
	}

	sink.working = false
	sink.toolTS = journal.FormatTS(base.Add(3 * time.Minute))
	clock = base.Add(3 * time.Minute)
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers at turn boundary = (%v, %v)", done, err)
	}
	if got := proc.got(); len(got) != 1 || got[0] != frame {
		t.Fatalf("frames after turn end = %q, want the held correction once", got)
	}
	sink.answers[8] = [2]string{journal.FormatTS(base.Add(4 * time.Minute)), ""}
	clock = base.Add(4 * time.Minute)
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers after answer = (%v, %v)", done, err)
	}
	out := decodeSteerOutcome(t, steerPair(t, eng, runID, 1))
	if out.Delivered == nil || !*out.Delivered {
		t.Fatalf("queued correction after turn end = %+v, want delivered:true", out)
	}
}

// MUST/CDT-967 AC4: a mid-turn workflow halt keeps the slot and runner and
// sends no cancel; enforcement resumes only after the host turn has ended.
func TestCDT967WorkflowHaltDefersSlotAndCancelDuringWorkingTurn(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	writeHostRunCap(t, 2)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	const runID = "CDT-967-WORKFLOW-HALT"
	a := nativeAgent()
	owner := a.owner()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	m.Slots = q
	token, err := m.Claim(ctx, owner, "CDT-967", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	req := queue.Request{RunID: runID, Runner: runID, Model: "sonnet", Host: admissionHost}
	granted, err := q.Grant(ctx, owner, token, req)
	if err != nil || !granted {
		t.Fatalf("grant = %v, %v", granted, err)
	}
	st := state(t, eng, runID)
	writeCards(t, "CDT-967", cardLineTS(t, "CDT-967", "halt", "1", 70, st.AttemptTS))
	sink := &cdt967WorkingSink{working: true, named: true, stopFrame: `{"method":"session/cancel"}`}
	a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
	proc := &cdt874C4Proc{done: make(chan error)}
	ad := &admission{adm: q, token: token, req: req}
	var consumed parkConsumed
	if done, err := a.workflowEnd(ctx, m, token, runID, proc, ad, &consumed); done || err != nil {
		t.Fatalf("workflowEnd halt = (%v, %v)", done, err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:workflow_halt" {
		t.Fatalf("state after mid-turn card = %q", got)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("slot during working turn = %q, want held", got)
	}
	if done, err := a.workflowEnd(ctx, m, token, runID, proc, ad, &consumed); done || err != nil {
		t.Fatalf("parked workflowEnd = (%v, %v)", done, err)
	}
	if len(proc.got()) != 0 {
		t.Fatalf("working turn sent a cancel: frames=%q", proc.got())
	}

	sink.working = false
	if done, err := a.workflowEnd(ctx, m, token, runID, proc, ad, &consumed); done || err != nil {
		t.Fatalf("turn-end workflowEnd = (%v, %v)", done, err)
	}
	if len(proc.got()) != 1 {
		t.Fatalf("turn end did not enforce the parked stop: frames=%q", proc.got())
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Fatalf("slot after turn end = %q, want released", got)
	}
}

// MUST/CDT-967 AC4: the operator correction path itself keeps the working
// turn's slot and delivers the queued frame only after the turn ends.
func TestCDT967CorrectionAfterMidTurnWorkflowHaltDeliversAfterTurnEnd(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	writeHostRunCap(t, 2)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	const runID = "CDT-967-WORKFLOW-CORRECTION"
	a := nativeAgent()
	owner := a.owner()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, owner, "CDT-967", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	req := queue.Request{RunID: runID, Runner: runID, Model: "sonnet", Host: admissionHost}
	granted, err := q.Grant(ctx, owner, token, req)
	if err != nil || !granted {
		t.Fatalf("grant = %v, %v", granted, err)
	}
	st := state(t, eng, runID)
	writeCards(t, "CDT-967", cardLineTS(t, "CDT-967", "halt", "1", 70, st.AttemptTS))
	sink := &cdt967WorkingSink{sessionID: "sess-967", working: true, named: true,
		stopFrame: `{"method":"session/cancel"}`, answers: map[int][2]string{}}
	a.registerRunnerHost(runID, Native{Stdout: sink, Stderr: io.Discard}, "grok")
	proc := &cdt874C4Proc{done: make(chan error)}
	ad := &admission{adm: q, token: token, req: req}
	var consumed parkConsumed
	if done, err := a.workflowEnd(ctx, m, token, runID, proc, ad, &consumed); done || err != nil {
		t.Fatalf("workflowEnd halt = (%v, %v)", done, err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:workflow_halt" {
		t.Fatalf("state after mid-turn card = %q", got)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("slot during working turn = %q, want held", got)
	}
	if err := writePIDFile(runID, os.Getpid(), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	const correction = "hold this correction after the halt"
	frame := acpPromptFrame(9, "sess-967", correction)
	if err := a.SteerFrame(ctx, eng, runID, correction, func(int64) string { return frame }); err != nil {
		t.Fatalf("SteerFrame during the working halt: %v", err)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("slot after the correction resume = %q, want held", got)
	}
	var sd steerDelivery
	if done, err := a.deliverSteers(ctx, m, token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers during the working turn = (%v, %v)", done, err)
	}
	if got := proc.got(); len(got) != 0 {
		t.Fatalf("working turn wrote or cancelled frames: %q", got)
	}
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("working halt closed the correction: %s", e.Outcome)
	}

	sink.working = false
	sink.idle = true
	sink.idleName = true
	if done, err := a.deliverSteers(ctx, m, token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers after turn end = (%v, %v)", done, err)
	}
	if got := proc.got(); len(got) != 1 || got[0] != frame {
		t.Fatalf("frames after turn end = %q, want the held correction once", got)
	}
	sink.answers[9] = [2]string{journal.FormatTS(time.Now().UTC()), ""}
	if done, err := a.deliverSteers(ctx, m, token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers after host answer = (%v, %v)", done, err)
	}
	out := decodeSteerOutcome(t, steerPair(t, eng, runID, 1))
	if out.Delivered == nil || !*out.Delivered {
		t.Fatalf("correction after turn end = %+v, want delivered:true", out)
	}
}

func cdt967ExitRun(t *testing.T, runID string, restarts int) (*journal.Engine, *run.Machine, *Agent, *int64) {
	t.Helper()
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	for i := 0; i < restarts; i++ {
		observation := `{"correction_seq":1,"message":"correction"}`
		if err := m.RepairKeyed(context.Background(), a.owner(), *token, cdt967CorrectionRestartTarget,
			observation, "correction restart", fmt.Sprintf("cdt967:restart:%s:%d", runID, i)); err != nil {
			t.Fatal(err)
		}
	}
	return eng, m, a, token
}

// MUST/CDT-967 AC3: the first immediate exit parks for the one backoff restart;
// the exit after that restart lands one halt carrying code and stderr tail.
func TestCDT967RunnerExitSuspendsThenHaltsWithExitCause(t *testing.T) {
	t.Run("first exit suspends", func(t *testing.T) {
		const runID = "CDT-967-EXIT-FIRST"
		eng, m, a, token := cdt967ExitRun(t, runID, 1)
		proc := &cdt874C4Proc{done: make(chan error)}
		err := a.runnerExit(context.Background(), m, *token, runID, proc,
			&shimExitError{code: 23, stderr: "fatal replacement"}, &handshake{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		st := state(t, eng, runID)
		if !st.IsSuspended() {
			t.Fatalf("first exit state = %s, want suspended", st.Name())
		}
		if len(st.Repairs) != 2 {
			t.Fatalf("exit repair rows = %d, want restart plus exit", len(st.Repairs))
		}
	})
	t.Run("second exit halts once", func(t *testing.T) {
		const runID = "CDT-967-EXIT-SECOND"
		eng, m, a, token := cdt967ExitRun(t, runID, 2)
		proc := &cdt874C4Proc{done: make(chan error)}
		err := a.runnerExit(context.Background(), m, *token, runID, proc,
			&shimExitError{code: 24, stderr: "second fatal"}, &handshake{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		st := state(t, eng, runID)
		if len(st.Halts) != 1 || st.Halt == nil || st.Halt.Detail != "runner exited (code 24): second fatal" {
			t.Fatalf("second exit state = %s halts=%+v", st.Name(), st.Halts)
		}
	})
}

// MUST/CDT-967 AC3: an exit belongs to the latest correction episode, not to
// restart rows left by an earlier delivered correction.
func TestCDT967CorrectionRestartEpisodeUsesLatestCorrection(t *testing.T) {
	st := &journal.State{
		Repairs: []journal.Repair{
			{Target: cdt967CorrectionRestartTarget, Observation: `{"correction_seq":1,"message":"old"}`},
			{Target: cdt967CorrectionRestartTarget, Observation: `{"correction_seq":3,"message":"new"}`},
		},
		Effects: []journal.RecordedEffect{
			{Seq: 2, Effect: EffectSteer, Intent: json.RawMessage(`{"message":"old"}`),
				Outcome: json.RawMessage(`{"delivered":true}`), OutcomeSeq: 3},
			{Seq: 4, Effect: EffectSteer, Intent: json.RawMessage(`{"message":"new"}`),
				Outcome: json.RawMessage(`{"delivered":false}`), OutcomeSeq: 5},
		},
	}
	restarts, correctionSeq, active := cdt967CorrectionRestartEpisode(st)
	if !active || restarts != 1 || correctionSeq != 4 {
		t.Fatalf("episode = (%d, %d, %v), want (1, 4, true)", restarts, correctionSeq, active)
	}
}

// MUST/CDT-967 AC1/AC5: an explicit capture end wins over a stale session log.
func TestCDT967WorkingTurnHonorsCaptureEndBeforeSessionFallback(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	const runID = "CDT-967-CAPTURE-END"
	const sessionID = "sess-967-capture-end"
	dir, reason := sessiontree.GrokSessionDir(sessiontree.Grok, sessionID, roots)
	if dir == "" {
		t.Fatalf("session dir: %s", reason)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"),
		[]byte(`{"ts":"2026-12-31T12:00:00Z","type":"turn_started"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sink := &cdt967WorkingSink{sessionID: sessionID, working: false, named: true}
	a := &Agent{SessionRoots: roots, Now: func() time.Time {
		return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	}}
	a.registerRunnerHost(runID, Native{Stdout: sink}, "grok")
	if a.workingTurn(runID) {
		t.Fatal("a captured turn end fell back to a stale session event log")
	}
	sink.named = false
	if !a.workingTurn(runID) {
		t.Fatal("an unnamed capture did not fall back to the structured session tree")
	}
}

// MUST/CDT-967 AC1/AC5: recorded update envelopes and timestamp ordering use
// structured turn signals only, never assistant prose.
func TestCDT967SessionWorkingTurnUsesNewestStructuredSignal(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	newDir := func(t *testing.T, id string) string {
		t.Helper()
		dir, reason := sessiontree.GrokSessionDir(sessiontree.Grok, id, roots)
		if dir == "" {
			t.Fatalf("session dir: %s", reason)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	write := func(t *testing.T, dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	event := func(kind string, at time.Time) string {
		return fmt.Sprintf(`{"ts":%q,"type":%q}`, journal.FormatTS(at), kind)
	}
	update := func(kind string, at time.Time) string {
		return fmt.Sprintf(`{"timestamp_us":%d,"params":{"update":{"sessionUpdate":%q}}}`,
			at.UnixNano()/1000, kind)
	}
	working := func(id string) bool {
		got, _ := SessionWorkingTurnSignalsAt(sessiontree.Grok, id, roots, base)
		return got
	}

	t.Run("recorded update envelope opens a working turn", func(t *testing.T) {
		dir := newDir(t, "sess-967-update")
		write(t, dir, "events.jsonl", event("turn_ended", base.Add(-time.Minute))+"\n")
		write(t, dir, "updates.jsonl", update("tool_call", base)+"\n")
		if !working("sess-967-update") {
			t.Fatal("the recorded params.update tool_call did not name live progress")
		}
	})

	t.Run("an agent message update opens a working turn", func(t *testing.T) {
		dir := newDir(t, "sess-967-agent-message")
		write(t, dir, "events.jsonl", event("turn_ended", base.Add(-time.Minute))+"\n")
		write(t, dir, "updates.jsonl", update("agent_message_chunk", base)+"\n")
		if !working("sess-967-agent-message") {
			t.Fatal("the structured agent message update did not name live progress")
		}
	})

	t.Run("a later event end beats a stale update", func(t *testing.T) {
		dir := newDir(t, "sess-967-ended")
		write(t, dir, "events.jsonl", strings.Join([]string{
			event("turn_started", base.Add(-2*time.Minute)),
			event("tool_started", base.Add(-time.Minute)),
			event("turn_ended", base),
		}, "\n")+"\n")
		write(t, dir, "updates.jsonl", update("tool_call", base.Add(-30*time.Second))+"\n")
		if working("sess-967-ended") {
			t.Fatal("a stale update kept an ended turn working")
		}
	})

	t.Run("event timestamps decide within one log", func(t *testing.T) {
		dir := newDir(t, "sess-967-out-of-order")
		write(t, dir, "events.jsonl", strings.Join([]string{
			event("turn_ended", base),
			event("turn_started", base.Add(-2*time.Minute)),
		}, "\n")+"\n")
		if working("sess-967-out-of-order") {
			t.Fatal("an older appended turn start overrode the newest turn end")
		}
	})

	t.Run("assistant prose is not a turn signal", func(t *testing.T) {
		dir := newDir(t, "sess-967-prose")
		write(t, dir, "events.jsonl", `{"type":"assistant","content":"turn_started tool_started"}`+"\n")
		if SessionWorkingTurn(sessiontree.Grok, "sess-967-prose", roots) {
			t.Fatal("assistant prose named a working turn")
		}
	})
}

func cdt967TestSessionDir(t *testing.T, roots sessiontree.Roots, id string) string {
	t.Helper()
	dir, reason := sessiontree.GrokSessionDir(sessiontree.Grok, id, roots)
	if dir == "" {
		t.Fatalf("session dir: %s", reason)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// MUST/CDT-967 AC5: a tool completion cannot open or reopen a turn; only an
// already-open tool keeps the surrounding working reading alive.
func TestCDT967ToolCompletedStateTransitions(t *testing.T) {
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	line := func(kind string, at time.Time) string {
		return fmt.Sprintf(`{"ts":%q,"type":%q}`, journal.FormatTS(at), kind)
	}
	for _, tc := range []struct {
		name    string
		lines   []string
		updates bool
		want    bool
	}{
		{name: "bare completion does not open a turn", lines: []string{line("tool_completed", base)}, want: false},
		{name: "completion without an open tool ends the reading", lines: []string{line("turn_started", base.Add(-time.Minute)), line("tool_completed", base)}, want: false},
		{name: "completion after an open tool stays working", lines: []string{line("turn_started", base.Add(-time.Minute)), line("tool_started", base.Add(-time.Second)), line("tool_completed", base)}, want: true},
		{name: "completion after an end stays ended", lines: []string{line("turn_ended", base.Add(-time.Minute)), line("tool_completed", base)}, want: false},
		{name: "truncated tail keeps a working reading without a turn start", lines: []string{line("agent_message_chunk", base.Add(-time.Minute)), line("tool_completed", base)}, want: true},
		{name: "update completion after an end stays ended", lines: []string{line("turn_completed", base.Add(-time.Minute)), line("tool_completed", base)}, updates: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := workingTurnLines(tc.lines, tc.updates).working; got != tc.want {
				t.Fatalf("working = %v, want %v", got, tc.want)
			}
		})
	}
}

// MUST/CDT-967 AC5: a running helper is sufficient without any event or update
// line, and an unreadable helper row fails closed rather than looking idle.
func TestCDT967SessionWorkingTurnSubagentSignals(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	t.Run("running meta only", func(t *testing.T) {
		dir := cdt967TestSessionDir(t, roots, "sess-967-subagent-only")
		if err := os.MkdirAll(filepath.Join(dir, "subagents", "helper"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "subagents", "helper", "meta.json"), []byte(`{"status":"running"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if !SessionWorkingTurn(sessiontree.Grok, "sess-967-subagent-only", roots) {
			t.Fatal("a running subagent without event/update signals did not name a working turn")
		}
	})
	t.Run("unreadable meta fails closed", func(t *testing.T) {
		dir := cdt967TestSessionDir(t, roots, "sess-967-subagent-unreadable")
		if err := os.MkdirAll(filepath.Join(dir, "subagents", "helper", "meta.json"), 0o755); err != nil {
			t.Fatal(err)
		}
		if !SessionWorkingTurn(sessiontree.Grok, "sess-967-subagent-unreadable", roots) {
			t.Fatal("an unreadable subagent row was treated as idle")
		}
	})
	t.Run("stale running meta expires", func(t *testing.T) {
		dir := cdt967TestSessionDir(t, roots, "sess-967-subagent-stale")
		meta := filepath.Join(dir, "subagents", "helper", "meta.json")
		if err := os.MkdirAll(filepath.Dir(meta), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(meta, []byte(`{"status":"running"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(meta, old, old); err != nil {
			t.Fatal(err)
		}
		if SessionWorkingTurn(sessiontree.Grok, "sess-967-subagent-stale", roots) {
			t.Fatal("a stale running helper row kept the turn working")
		}
	})
	t.Run("helper rows are capped", func(t *testing.T) {
		dir := cdt967TestSessionDir(t, roots, "sess-967-subagent-capped")
		for i := 0; i < 201; i++ {
			name := fmt.Sprintf("helper-%03d", i)
			meta := filepath.Join(dir, "subagents", name, "meta.json")
			if err := os.MkdirAll(filepath.Dir(meta), 0o755); err != nil {
				t.Fatal(err)
			}
			status := "completed"
			if i == 0 {
				status = "running"
			}
			if err := os.WriteFile(meta, []byte(fmt.Sprintf(`{"status":%q}`, status)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if SessionWorkingTurn(sessiontree.Grok, "sess-967-subagent-capped", roots) {
			t.Fatal("a helper outside the row cap kept the turn working")
		}
	})
}

// MUST/CDT-967 AC2/AC5: a dead runner's old turn start cannot suppress the
// undelivered-correction restart forever.
func TestCDT967SessionWorkingTurnExpiresStaleSignal(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	dir := cdt967TestSessionDir(t, roots, "sess-967-stale")
	old := time.Now().UTC().Add(-time.Hour)
	line := fmt.Sprintf(`{"ts":%q,"type":"turn_started"}`, journal.FormatTS(old))
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if SessionWorkingTurn(sessiontree.Grok, "sess-967-stale", roots) {
		t.Fatal("a turn start older than the structured-signal bound stayed working")
	}
}
