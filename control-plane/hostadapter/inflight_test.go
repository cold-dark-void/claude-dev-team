package hostadapter

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
)

// captureLogTo points the capture's unknown-id log at a buffer for one test.
func captureLogTo(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := captureLog
	captureLog = &buf
	t.Cleanup(func() { captureLog = prev })
	return &buf
}

// AC2: a response for a request this client never sent is ignored with one log
// line — never a crash, never a dropped turn end. The turn-end reading keys on
// the frame's shape, so the stranger's answer cannot cost the run its turn.
func TestCaptureIgnoresAResponseForAnIDItNeverSent(t *testing.T) {
	log := captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(4)

	// The client's own frames answer nothing: the session response (the id the
	// capture was built with) and the prompt response of the frame the node
	// agent wrote.
	writeLines(t, cap, acpSessionNewResponse)
	// Host noise that is not a response names nothing.
	writeLines(t, cap, acpChunkFrame("mid-turn text\n"),
		`{"jsonrpc":"2.0","method":"session/update","params":{}}`,
		`{"jsonrpc":"2.0","id":4,"method":"session/prompt"}`, "plain session text")
	if got := log.String(); got != "" {
		t.Fatalf("the capture logged a frame it should read silently: %q", got)
	}
	if cap.TurnEnded() {
		t.Error("TurnEnded on a request frame: the reading keys on the response shape")
	}

	writeLines(t, cap, `{"jsonrpc":"2.0","id":99,"result":{"ok":true}}`)
	if n := strings.Count(log.String(), "request id 99"); n != 1 {
		t.Fatalf("unknown-id log lines = %d, want exactly one: %q", n, log.String())
	}
	if !strings.Contains(log.String(), "SPEC-044 CDT-829 AC2") {
		t.Errorf("the log line names no requirement: %q", log.String())
	}
	// One line per id, not per frame.
	writeLines(t, cap, `{"jsonrpc":"2.0","id":99,"result":{"ok":true}}`,
		`{"jsonrpc":"2.0","id":99,"error":{"code":-32601,"message":"no such method"}}`)
	if n := strings.Count(log.String(), "request id 99"); n != 1 {
		t.Errorf("unknown-id log lines = %d after repeats, want one: %q", n, log.String())
	}

	// The turn still closes: the stranger's answer cost the run nothing.
	writeLines(t, cap, cdt819PromptAnswer)
	if !cap.TurnEnded() {
		t.Error("TurnEnded = false after the prompt response: an unknown id dropped " +
			"the turn end (AC2)")
	}
	if cap.SessionID() == "" {
		t.Error("the session id was lost across the unknown frame")
	}
}

// AC2: the in-flight id rides the restart. The capture of the reattached client
// matches the response of the frame the previous client wrote, and the id is
// the reading the surfaces report.
func TestCaptureMatchesTheInflightFrameAcrossTheRestart(t *testing.T) {
	log := captureLogTo(t)
	cap := NewCapture(HostGrok)
	if got := cap.InflightRequestID(); got != 0 {
		t.Errorf("InflightRequestID on a fresh capture = %d, want 0", got)
	}
	cap.NoteInflight(4)
	cap.NoteInflight(0)
	if got := cap.InflightRequestID(); got != 4 {
		t.Errorf("InflightRequestID = %d, want the id the shim reported (AC2)", got)
	}
	writeLines(t, cap, acpSessionNewResponse, cdt819PromptAnswer)
	if got := log.String(); got != "" {
		t.Errorf("the response of the in-flight frame was read as a stranger's: %q", got)
	}
	if !cap.TurnEnded() {
		t.Error("the turn of the frame written before the restart did not close (AC2)")
	}
}

// AC2: the frames the node agent writes are known to the capture through the
// runner seam — the id of a written frame is recorded before the write.
func TestCaptureSeamRecordsTheAgentFrameIDs(t *testing.T) {
	log := captureLogTo(t)
	cap := NewCapture(HostGrok)
	writeLines(t, cap, acpSessionNewResponse)
	// The node agent's frame writer records the id of every frame it sends.
	cap.NoteRequestID(2)
	cap.NoteRequestID(3)
	writeLines(t, cap,
		`{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"ok":true}}`)
	if got := log.String(); got != "" {
		t.Errorf("the answers to the agent's own frames were logged as unknown: %q", got)
	}
}

// AC2/AC5: a node agent with no shim reattach route is the answer the takeover
// expects — the refusal names the CDT-660 fallback, and no run is left half
// attached.
func TestAdoptRefusesAnAgentWithNoReattachRoute(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	cap, err := a.Adopt(context.Background(), nil, AdoptRequest{
		RunID: "CDT-829", Host: HostGrok})
	if err == nil {
		t.Fatal("the adopt of an agent with no reattach route answered no error")
	}
	if !strings.Contains(err.Error(), "reattach route") ||
		!strings.Contains(err.Error(), "re-spawn") {
		t.Errorf("the refusal names no fallback road: %v", err)
	}
	if cap != nil {
		t.Error("the refused adopt handed back a capture: nothing is attached")
	}
	if got := len(f.starts); got != 0 {
		t.Errorf("starts = %d, want 0", got)
	}
}

// AC1: the runner of a shim-backed run is named per run, and a node agent with
// no shim route keeps today's native runner.
func TestRunnerForNamesTheShimRouteOfTheRun(t *testing.T) {
	c := &Client{A: &agent.Agent{Runner: agent.Native{}}}
	if got := c.runnerFor(io.Discard); got.Name() != agent.RunnerNative {
		t.Errorf("runner of a plain node agent = %v, want the native child spawn", got)
	}
	if _, ok := c.runnerFor(io.Discard).(agent.Native); !ok {
		t.Error("a plain node agent does not ride the native runner")
	}
	shimRunner := &agent.ShimRunner{Native: agent.Native{}}
	c = &Client{A: &agent.Agent{Runner: shimRunner}}
	got := c.runnerFor(io.Discard)
	sh, ok := got.(*agent.ShimRunner)
	if !ok {
		t.Fatalf("runner of a shim-backed node agent = %T, want the shim runner", got)
	}
	if sh.Native.Stdout != io.Discard {
		t.Error("the per-run shim runner names no session sink")
	}
	if sh == shimRunner {
		t.Error("the shim runner is shared between runs: a run's capture is a field " +
			"the next start overwrites (CDT-805 AC3)")
	}
}
