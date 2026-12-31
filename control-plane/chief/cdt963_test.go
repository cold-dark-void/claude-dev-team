package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// MUST/CDT-963 AC1: every failed correction takes the restart path, whatever
// its error text says.
func TestCDT963AnyFailedCorrectionIsRestartable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		error string
	}{
		{name: "queue bound", error: "no delivery within 5m0s: the queued correction was never written to the session"},
		{name: "answer bound", error: "no host answer within 5m0s: the steer frame's request id 3 was never answered"},
		{name: "third error", error: "host refused the correction"},
		{name: "empty error", error: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !cdt958DeadlineFailure(CorrectionReport{State: CorrectionFailed, Error: tc.error}) {
				t.Fatalf("failed correction with error %q is not restartable", tc.error)
			}
		})
	}
}

func cdt963SeedFailedCorrection(t *testing.T, h *cdt958RestartHarness, message, errorText string) {
	t.Helper()
	premiseKey := fmt.Sprintf("agent:premise:%s#1", h.runID)
	deadline := time.Now().Add(10 * time.Second)
	for {
		closed := false
		for _, e := range stateOfRun(t, h.eng, h.runID).Effects {
			if e.Key == premiseKey && e.OutcomeSeq != 0 {
				closed = true
			}
		}
		cap := h.seam.capture(h.runID)
		idle, named := false, false
		if cap != nil {
			idle, named = cap.Idle()
		}
		if closed && named && idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("initial premise never became ready: closed=%v idle=%v named=%v", closed, idle, named)
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := stateOfRun(t, h.eng, h.runID)
	m := run.New(h.eng, h.runID)
	key := fmt.Sprintf("agent:steer:%s#1", h.runID)
	seq, _, err := m.Intent(context.Background(), st.Owner, st.Token, key, agent.EffectSteer,
		map[string]any{"message": message})
	if err != nil {
		t.Fatalf("seed correction intent: %v", err)
	}
	if _, err := m.Outcome(context.Background(), st.Owner, st.Token, seq, agent.EffectSteer,
		map[string]any{"delivered": false, "error": errorText}); err != nil {
		t.Fatalf("seed correction outcome: %v", err)
	}
}

func cdt963StopRunner(t *testing.T, h *cdt958RestartHarness) {
	t.Helper()
	pidPath := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "runs", "agent", h.runID+".pid")
	raw, err := os.ReadFile(pidPath)
	if err == nil {
		var rec struct {
			RunnerPID int `json:"runner_pid"`
		}
		if json.Unmarshal(raw, &rec) == nil && rec.RunnerPID > 0 {
			if proc, procErr := agent.FindProcess(rec.RunnerPID); procErr == nil {
				_ = proc.Stop(0)
			}
		}
	}
	end := h.seam.supervisionEnd(h.runID)
	if end == nil {
		return
	}
	select {
	case <-end:
	case <-time.After(20 * time.Second):
		t.Fatalf("old supervision did not end after its runner stopped")
	}
}

func cdt963AwaitPhase(t *testing.T, h *cdt958RestartHarness, phase string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		raw, err := os.ReadFile(h.files.phase)
		if err == nil && strings.Contains(string(raw), phase) {
			return
		}
		if time.Now().After(deadline) {
			spawns, _ := os.ReadFile(h.files.spawns)
			frames, _ := os.ReadFile(h.files.frames)
			t.Fatalf("spawn phase %q never landed: phase=%q spawns=%q frames=%q", phase, raw, spawns, frames)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func cdt963SessionEventsNotCancelled(t *testing.T, h *cdt958RestartHarness) {
	t.Helper()
	home, err := outputRoots.home()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), h.beforeSession, "events.jsonl")
	writeFile(t, path, strings.Join([]string{
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(time.Now().Add(-time.Minute)), ""),
		cdt859EventLine(sessionEventToolCompleted, journal.FormatTS(time.Now()), "ok"),
	}, "\n")+"\n")
}

// MUST/CDT-963 AC1: both bound errors and an unrelated error restart once on
// the same session, without a cancelled-turn reading or error-prefix match.
func TestCDT963FailedCorrectionRestartsOnceForEveryError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		error string
	}{
		{name: "queue bound", error: "no delivery within 5m0s: the queued correction was never written to the session"},
		{name: "answer bound", error: "no host answer within 5m0s: the steer frame's request id 3 was never answered"},
		{name: "third error", error: "host refused the correction"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := cdt958NewRestartHarness(t, "grok-cdt-963-"+strings.ReplaceAll(tc.name, " ", "-"), true)
			cdt963SessionEventsNotCancelled(t, h)
			const message = "QUEUED-CORRECTION-958 apply the seeded correction"
			cdt963SeedFailedCorrection(t, h, message, tc.error)
			before := stateOfRun(t, h.eng, h.runID)
			h.scan(t)
			cdt860AwaitPhase(t, h.files, 2)
			got := cdt855WaitCorrections(t, h.srv, h.runID, 2, CorrectionInjected)
			if !strings.Contains(got[1].Message, message) {
				t.Fatalf("replacement correction = %+v", got[1])
			}
			after := stateOfRun(t, h.eng, h.runID)
			if after.RunID != before.RunID || after.ClaimCount != before.ClaimCount {
				t.Errorf("restart changed run identity: before=%+v after=%+v", before, after)
			}
			if gotSession := SessionIDFromEvents(eventsOf(t, h.eng, h.runID)); gotSession != h.beforeSession {
				t.Errorf("session changed: before=%q after=%q", h.beforeSession, gotSession)
			}
			if n := h.restartRows(t); n != 1 {
				t.Errorf("restart repair rows = %d, want one", n)
			}
			if n := cdt860SpawnCount(t, h.files); n != 2 {
				t.Errorf("runner spawns = %d, want one restart", n)
			}
			if after.Halt != nil {
				t.Errorf("successful restart landed a halt: %+v", after.Halt)
			}
		})
	}
}

// MUST/CDT-963 AC2: the readiness wait uses the same overridable bound and
// clock as the correction-delivery wait. The fake clock makes 30 s and 5 m
// deterministic; production still defaults to agent.DefaultSteerAnswerWait.
func TestCDT963ReadinessWaitDeliversAfterThirtySeconds(t *testing.T) {
	h := cdt958NewRestartHarness(t, "grok-cdt-963-ready-30s", true)
	const message = "QUEUED-CORRECTION-958 ready after thirty seconds"
	cdt963SeedFailedCorrection(t, h, message, "host refused the correction")
	start := time.Now().UTC()
	now := start
	h.c.Now = func() time.Time { return now }
	h.c.CorrectionDeliveryWait = 5 * time.Minute
	calls := 0
	h.c.CorrectionReady = func(string) bool {
		calls++
		if calls == 1 {
			now = now.Add(30 * time.Second)
			return false
		}
		return true
	}
	h.scan(t)
	cdt855WaitCorrections(t, h.srv, h.runID, 2, CorrectionInjected)
	if now.Sub(start) != 30*time.Second || calls < 2 {
		t.Fatalf("readiness clock = %s after %d polls, want 30s", now.Sub(start), calls)
	}
	if st := stateOfRun(t, h.eng, h.runID); st.Halt != nil {
		t.Fatalf("ready replacement landed a halt: %+v", st.Halt)
	}
}

func TestCDT963NeverReadyHaltsAtBoundAndAutoResumeWaitsAgain(t *testing.T) {
	h := cdt958NewRestartHarness(t, "grok-cdt-963-never-ready", false)
	const message = "QUEUED-CORRECTION-958 never ready"
	cdt963SeedFailedCorrection(t, h, message, "host refused the correction")
	start := time.Now().UTC()
	now := start
	h.c.Now = func() time.Time { return now }
	const bound = 5 * time.Minute
	h.c.CorrectionDeliveryWait = bound
	readyPhase := "ready 2\n"
	h.c.CorrectionReady = func(string) bool {
		cdt963AwaitPhase(t, h, readyPhase)
		now = now.Add(bound)
		return false
	}
	h.scan(t)
	if now.Sub(start) < bound {
		t.Fatalf("first halt landed before the bound: clock advanced %s", now.Sub(start))
	}
	st := stateOfRun(t, h.eng, h.runID)
	if st.Name() != "halted:"+run.ReasonStalled || st.Halt == nil ||
		st.Halt.Detail != cdt958CorrectionRestartDetail || len(st.Halts) != 1 {
		t.Fatalf("first never-ready state = %s halts=%+v", st.Name(), st.Halts)
	}

	// The takeover's automatic resume is a new runner. The correction repair
	// scan gives that runner the same ready bound before another halt. End the
	// old supervision while the halt still owns the close, as a restarted
	// chiefd's dead supervisor would be, before starting the replacement.
	cdt963StopRunner(t, h)
	rep, err := h.c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("automatic resume: %v", err)
	}
	if len(rep.Taken) != 1 || len(rep.Refused) != 0 {
		t.Fatalf("automatic resume report = %+v, want one taken and no refusals", rep)
	}
	readyPhase = "ready 3\n"
	h.scan(t)
	if now.Sub(start) < 2*bound {
		t.Fatalf("auto-resume halt landed before a second bound: clock advanced %s", now.Sub(start))
	}
	st = stateOfRun(t, h.eng, h.runID)
	if st.Name() != "halted:"+run.ReasonStalled || len(st.Halts) != 2 {
		t.Fatalf("auto-resume state = %s halts=%+v, want two bound halts", st.Name(), st.Halts)
	}
	if n := cdt860SpawnCount(t, h.files); n != 3 {
		t.Errorf("runner spawns = %d, want initial plus two restarts/resumes", n)
	}
}

func cdt963LiveOrphan(t *testing.T) int {
	t.Helper()
	out, err := exec.Command("sh", "-c", "sleep 30 </dev/null >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Sscanf(string(out), "%d", &pid); err != nil || pid <= 0 {
		t.Fatalf("orphan pid = %q (%v)", out, err)
	}
	t.Cleanup(func() {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Kill()
		}
	})
	return pid
}

func cdt963RealHaltedChief(t *testing.T, reason string) (*Chief, *httptest.Server, string) {
	t.Helper()
	eng := newEngineWideStall(t)
	files := cdt860S118Env(t)
	writeFile(t, files.spawns, "spawn 1\n")
	hostCLI := cdt860S118HostCLI(t, cdt958RestartScript(true))
	const runID = "grok-cdt-963-own-pid"
	c, _ := cdt860S118Chief(t, eng, runID, hostCLI, time.Second)
	owner := fmt.Sprintf("%s-%d", agent.Owner, os.Getpid())
	seedTakeoverRunning(t, eng, runID, owner, "grok")
	seedSessionRow(t, eng, runID, grokSeamSessionID, true)
	if err := run.New(eng, runID).Halt(context.Background(), owner, 1, reason, "watchdog"); err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "runs", "agent", runID+".pid")
	writeFile(t, pidPath, fmt.Sprintf(`{"runner_pid":%d,"supervisor_pid":%d}`, cdt963LiveOrphan(t), os.Getpid()))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return c, srv, runID
}

// MUST/CDT-963 AC3: chiefd's own live supervisor PID is not a refusal for a
// halted run, and both operator verbs accept the same stalled session.
func TestCDT963StalledAcceptsResumeAndCorrectionsWithOwnSupervisorPID(t *testing.T) {
	for _, verb := range []string{"resume", "corrections"} {
		t.Run(verb, func(t *testing.T) {
			_, srv, runID := cdt963RealHaltedChief(t, run.ReasonStalled)
			path := "/v1/runs/" + runID + "/" + verb
			body := `{}`
			if verb == "corrections" {
				body = `{"message":"QUEUED-CORRECTION-958 resume through corrections"}`
			}
			status, raw := postStatus(t, srv, path, body)
			if status != http.StatusAccepted {
				t.Fatalf("POST %s = %d %s, want 202", verb, status, raw)
			}
			if strings.Contains(string(raw), fmt.Sprintf("pid %d supervises", os.Getpid())) {
				t.Fatalf("own supervisor PID refused the verb: %s", raw)
			}
			if verb == "corrections" {
				cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)
			}
		})
	}
}

// MUST/CDT-963 AC4: every named halt with a journaled session accepts at
// least one verb; corrections always resumes without spending the budget.
func TestCDT963NamedHaltMatrixNeverRefusesBothVerbs(t *testing.T) {
	reasons := []string{
		run.ReasonStalled, run.ReasonLeaseLost, run.ReasonReconcileFailed,
		run.ReasonBudgetExhausted, run.ReasonOperatorHalt, run.ReasonJournalInconsistent,
		run.ReasonHandshakeFailed, run.ReasonPremiseUndelivered, run.ReasonWorkflowHalt,
		run.ReasonOperatorAsk,
	}
	for _, reason := range reasons {
		t.Run(reason, func(t *testing.T) {
			status := map[string]int{}
			for _, verb := range []string{"resume", "corrections"} {
				eng := newEngine(t)
				ag := &actionsAgent{}
				c := newActionsChief(t, eng, ag)
				const runID = "CDT-963-matrix"
				seedResumableStallReason(t, eng, runID, "grok", "sess-"+runID, reason)
				srv := httptest.NewServer(c.Handler())
				body := `{}`
				if verb == "corrections" {
					body = `{"message":"operator correction resumes without budget"}`
				}
				code, raw := postStatus(t, srv, "/v1/runs/"+runID+"/"+verb, body)
				srv.Close()
				status[verb] = code
				if strings.Contains(string(raw), fmt.Sprintf("pid %d supervises", os.Getpid())) {
					t.Errorf("%s refusal names chiefd's PID: %s", verb, raw)
				}
				if verb == "corrections" {
					if code != http.StatusAccepted {
						t.Errorf("POST corrections on %s = %d %s, want 202", reason, code, raw)
					}
					if got := stateOfRun(t, eng, runID).Name(); got != "running" {
						t.Errorf("correction on %s left %s, want running", reason, got)
					}
				}
			}
			if status["resume"] != http.StatusAccepted && status["corrections"] != http.StatusAccepted {
				t.Errorf("both verbs refused %s: %+v", reason, status)
			}
			if reason == run.ReasonStalled && (status["resume"] != http.StatusAccepted || status["corrections"] != http.StatusAccepted) {
				t.Errorf("stalled must accept both: %+v", status)
			}
		})
	}
}

func TestCDT963SessionLessHaltsKeepRetryPath(t *testing.T) {
	for _, reason := range []string{run.ReasonHandshakeFailed, run.ReasonPremiseUndelivered} {
		t.Run(reason, func(t *testing.T) {
			eng := newEngine(t)
			ag := &actionsAgent{}
			c := newActionsChief(t, eng, ag)
			const runID = "CDT-963-no-session"
			seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
			m := run.New(eng, runID)
			if err := m.Halt(context.Background(), takeoverOwner, 1, reason, "no session opened"); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(c.Handler())
			defer srv.Close()
			for _, verb := range []string{"resume", "corrections"} {
				body := `{}`
				if verb == "corrections" {
					body = `{"message":"cannot steer without a session"}`
				}
				status, raw := postStatus(t, srv, "/v1/runs/"+runID+"/"+verb, body)
				if status == http.StatusAccepted || !strings.Contains(string(raw), "session") {
					t.Errorf("POST %s = %d %s, want a session refusal", verb, status, raw)
				}
			}
		})
	}
}

func cdt963WriteTranscript(t *testing.T, h *cdt958RestartHarness, record map[string]any) {
	t.Helper()
	home, err := outputRoots.home()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), h.beforeSession, "chat_history.jsonl")
	writeFile(t, path, string(raw)+"\n")
}

// MUST/CDT-963 AC5: a user-transcript tag is delivery even when the prompt
// request remains unanswered ten minutes later. Assistant output is not a
// delivery witness.
func TestCDT963SessionHeldCorrectionSurvivesTenMinuteUnansweredRequest(t *testing.T) {
	h := cdt958NewRestartHarness(t, "grok-cdt-963-session-held", false)
	const message = "QUEUED-CORRECTION-958 session already holds this"
	now := time.Now().UTC()
	h.seam.A.Now = func() time.Time { return now }
	h.seam.A.SteerAnswerWait = 5 * time.Minute
	h.seam.A.SteerQueueWait = 5 * time.Minute
	h.seam.A.SessionRoots.Home = outputRoots.home
	h.seam.A.SessionRoots.Cwd = outputRoots.cwd
	if err := h.c.Correct(context.Background(), CorrectRequest{RunID: h.runID, Message: message}); err != nil {
		t.Fatalf("queue correction: %v", err)
	}
	queued := cdt855WaitCorrections(t, h.srv, h.runID, 1, CorrectionQueued)
	tag := fmt.Sprintf("[correction_seq=%d]", queued[0].Seq)
	cdt963WriteTranscript(t, h, map[string]any{"type": "user", "content": message + " " + tag})
	got := cdt855WaitCorrections(t, h.srv, h.runID, 1, CorrectionInjected)
	if got[0].At == "" {
		t.Fatalf("injected correction has no received-prompt stamp: %+v", got[0])
	}
	now = now.Add(10 * time.Minute)
	h.scan(t)
	if n := cdt860SpawnCount(t, h.files); n != 1 {
		t.Errorf("session-held correction restarted the runner: spawns=%d", n)
	}
	if n := h.restartRows(t); n != 0 {
		t.Errorf("session-held correction journaled %d repair rows", n)
	}
	if got := cdt855WaitCorrections(t, h.srv, h.runID, 1, CorrectionInjected); got[0].State != CorrectionInjected {
		t.Fatalf("ten-minute unanswered request changed delivery: %+v", got[0])
	}
}

func TestCDT963TranscriptReadingIgnoresAssistantOutput(t *testing.T) {
	f := cdt859FixSession(t, grokSeamSessionID)
	const message = "QUEUED-CORRECTION-958 assistant mention only"
	const tag = "[correction_seq=41]"
	f.chatOutput(assistantText(message + " " + tag))
	if _, held := agent.SessionCorrectionHeld("grok", f.sid,
		sessiontree.Roots{Home: func() (string, error) { return f.home, nil }, Cwd: func() (string, error) { return f.cwd, nil }},
		tag, message); held {
		t.Fatal("assistant/model output witnessed a correction; only user/received-prompt records count")
	}
}

// MUST/CDT-963 AC6: the existing served correction entry carries the text the
// Needs-you card renders; no API field is added for the halt detail.
func TestCDT963NeedsYouCorrectionIsServed(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-963-card"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, "sess-"+runID, true)
	st := stateOfRun(t, eng, runID)
	m := run.New(eng, runID)
	seq, _, err := m.Intent(context.Background(), st.Owner, st.Token,
		"agent:steer:"+runID+"#1", agent.EffectSteer, map[string]any{"message": "failed correction card text"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(context.Background(), st.Owner, st.Token, seq, agent.EffectSteer,
		map[string]any{"delivered": false, "error": "host refused"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(context.Background(), st.Owner, st.Token, run.ReasonStalled, cdt958CorrectionRestartDetail); err != nil {
		t.Fatal(err)
	}
	c := newActionsChief(t, eng, &actionsAgent{})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	var detail RunDetail
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Halt == nil || detail.Halt.Detail != cdt958CorrectionRestartDetail || !detail.ResumeSupported {
		t.Fatalf("served halt/route = %+v / %v", detail.Halt, detail.ResumeSupported)
	}
	if len(detail.Corrections) != 1 || detail.Corrections[0].Message != "failed correction card text" ||
		detail.Corrections[0].State != CorrectionFailed || !detail.Corrections[0].Open {
		t.Fatalf("served corrections = %+v", detail.Corrections)
	}
}
