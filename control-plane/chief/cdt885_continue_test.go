package chief

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt885CompletedScript is a fake Grok ACP session: its premise ends completed
// with no tool frame, then it takes one correction, begins a new turn, and runs
// inspect. The files are the fake session's hermetic evidence.
func cdt885CompletedScript() string {
	return acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" > "$CDT885_PREMISE_OUT"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874IdleTurnEnd + `'; ` +
		`: > "$CDT885_COMPLETED_OUT"; ` +
		`read s; printf '%s\n' "$s" > "$CDT885_STEER_OUT"; ` +
		`msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
		`echo='{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"'$msg'"}}}}'; ` +
		`printf '%s\n' "$echo" | tee "$CDT885_ECHO_OUT"; ` +
		`sleep 0.1; ` +
		`turn='{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"session_info_update"}}}'; ` +
		`printf '%s\n' "$turn" | tee "$CDT885_TURN_OUT"; ` +
		`tool='{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"tool_call","toolCallId":"cdt885-tool","title":"inspect"}}}'; ` +
		`printf '%s\n' "$tool" | tee "$CDT885_TOOL_OUT"; ` +
		`done='{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"cdt885-tool","status":"completed"}}}'; ` +
		`printf '%s\n' "$done" | tee -a "$CDT885_TOOL_OUT"; ` +
		`sleep 5`
}

func cdt885CompletedChief(t *testing.T, eng *journal.Engine, runID string) (*Chief, *agent.Agent) {
	t.Helper()
	a := &agent.Agent{
		Runner:               agent.Native{Stderr: io.Discard},
		SteerAnswerWait:      500 * time.Millisecond,
		SteerQueueWait:       2 * time.Second,
		PremiseTurnBeginWait: 2 * time.Second,
	}
	seam := &cdt855Seam{Client: hostadapter.Client{A: a}, script: cdt885CompletedScript()}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	return c, a
}

func cdt885CompletedFiles(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"premise":   filepath.Join(dir, "premise"),
		"completed": filepath.Join(dir, "completed"),
		"steer":     filepath.Join(dir, "steer"),
		"echo":      filepath.Join(dir, "echo"),
		"turn":      filepath.Join(dir, "turn"),
		"tool":      filepath.Join(dir, "tool"),
	}
	for name, path := range files {
		t.Setenv("CDT885_"+strings.ToUpper(name)+"_OUT", path)
	}
	return files
}

func cdt885StartCompleted(t *testing.T, c *Chief, eng *journal.Engine, runID string, files map[string]string) {
	t.Helper()
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "CDT-885 completed turn", Text: "the defect premise",
		Host: hostadapter.HostGrok,
	})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %s, want %s", res.RunID, runID)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if isRunning(t, eng, runID) && runReady(runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	awaitJournaledSession(t, c, runID)
	for {
		if _, err := os.Stat(files["completed"]); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake session never ended its premise turn completed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func cdt885AwaitFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil && len(raw) > 0 {
			return string(raw)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s was not written", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func cdt885PostCorrection(t *testing.T, srv *httptest.Server, runID, message string) {
	t.Helper()
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
}

// MUST/CDT-885 AC2/AC3: a correction after a completed turn writes one
// session/prompt on the same session, begins a new turn, and closes injected
// when that turn and its real tool call land.
func TestCDT885ContinueAfterCompletedTurnStartsRealToolTurn(t *testing.T) {
	const runID = "CDT-885-CONTINUE"
	eng := newEngineWideStall(t)
	files := cdt885CompletedFiles(t)
	c, _ := cdt885CompletedChief(t, eng, runID)
	cdt885StartCompleted(t, c, eng, runID, files)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	cdt885PostCorrection(t, srv, runID, BrokenToolChainContinueMessage)
	cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)
	frame := readGrokPrompt(t, files["steer"])
	if frame.Method != "session/prompt" || frame.Params.SessionID != grokSeamSessionID {
		t.Fatalf("correction frame = %+v, want session/prompt on the original session", frame)
	}
	if len(frame.Params.Prompt) != 1 {
		t.Fatalf("prompt blocks = %+v, want one text block", frame.Params.Prompt)
	}
	text := frame.Params.Prompt[0].Text
	if text != BrokenToolChainContinueMessage {
		t.Errorf("continue text = %q, want the exact neutral sentence", text)
	}
	cdt885AwaitFile(t, files["turn"])
	var tool string
	deadline := time.Now().Add(4 * time.Second)
	for {
		raw, err := os.ReadFile(files["tool"])
		tool = string(raw)
		if err == nil && strings.Contains(tool, "inspect") && strings.Contains(tool, "completed") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake session tool frames = %q, want inspect completed", tool)
		}
		time.Sleep(20 * time.Millisecond)
	}
	echo := cdt885AwaitFile(t, files["echo"])
	if !strings.Contains(echo, "Continue from your last step") {
		t.Errorf("session echo = %q, want the neutral continue text", echo)
	}
}

// MUST/CDT-885 AC5: halted completed-turn shapes resume on a correction and
// deliver it to the same session instead of leaving it queued. The parked
// workflow halt and the non-parked operator halt both ride the real route.
func TestCDT885HaltedCompletedTurnCorrectionIsInjected(t *testing.T) {
	for _, tc := range []struct {
		name   string
		runID  string
		reason string
	}{
		{name: "workflow", runID: "CDT-885-HALTED-COMPLETE", reason: run.ReasonWorkflowHalt},
		{name: "operator", runID: "CDT-885-OPERATOR-COMPLETE", reason: run.ReasonOperatorHalt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngineWideStall(t)
			files := cdt885CompletedFiles(t)
			c, _ := cdt885CompletedChief(t, eng, tc.runID)
			cdt885StartCompleted(t, c, eng, tc.runID, files)
			st, err := eng.RunState(context.Background(), tc.runID)
			if err != nil {
				t.Fatal(err)
			}
			if err := run.New(eng, tc.runID).Halt(context.Background(), st.Owner, st.Token,
				tc.reason, "plan-approve"); err != nil {
				t.Fatalf("halt: %v", err)
			}
			srv := httptest.NewServer(c.Handler())
			defer srv.Close()

			posted := time.Now()
			cdt885PostCorrection(t, srv, tc.runID, "continue after plan-approve")
			cdt885AwaitFile(t, files["steer"])
			if elapsed := time.Since(posted); elapsed > 2*time.Second {
				t.Fatalf("halted correction write took %s, want within the overridden turn-begin window", elapsed)
			}
			got := cdt855WaitCorrections(t, srv, tc.runID, 1, CorrectionInjected)[0]
			if strings.Contains(got.State, "failed") || got.State != CorrectionInjected {
				t.Fatalf("halted correction = %+v, want injected", got)
			}
			frame := readGrokPrompt(t, files["steer"])
			if frame.Params.SessionID != grokSeamSessionID {
				t.Errorf("halted correction session = %q, want %q", frame.Params.SessionID, grokSeamSessionID)
			}
			cdt885AwaitFile(t, files["turn"])
		})
	}
}
