package hostadapter

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// SPEC-044 ### CDT-854 AC2 on the production launch path. The frames here are
// recorded bytes from live probes of the argv chiefd really starts
// (`grok agent --always-approve stdio`, SPEC-044 ### CDT-760 AC1 pins it):
// probe P-GK-ACP-5 (halt-stop) and its control run (halt-run-control).
//
// The recording settles the transport question the first cut got wrong: the
// production host auto-approves every tool call and sends this client no
// `session/request_permission` at all, so the permission-ask leg has nothing to
// answer on that path. What the host does honor is the client's
// `session/cancel` notification: sent mid-turn, at the tool boundary, it answers
// the in-flight `session/prompt` with `stopReason: "cancelled"`
// (`cancellationCategory: "MidTurnAbort"`) and the session's next tool call is
// never issued. The control run, same prompt and no cancel, ran both tool calls
// and answered `end_turn` — so the cancel is the stop, not the prompt ending on
// its own.

// canonicalJSON is one frame with its insignificant whitespace removed, so the
// frame this client encodes compares to the frame the probe recorded byte for
// byte.
func canonicalJSON(t *testing.T, frame string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(strings.TrimSpace(frame))); err != nil {
		t.Fatalf("frame is not JSON: %q: %v", frame, err)
	}
	return buf.String()
}

// countFrames counts the fixture lines that answer true of match — the shape
// check over the recording itself.
func countFrames(t *testing.T, name string, match func(string) bool) int {
	t.Helper()
	n := 0
	for _, l := range fixtureFrames(t, name) {
		if match(l) {
			n++
		}
	}
	return n
}

// fixtureLine finds the one fixture line whose method is the named method.
func fixtureLine(t *testing.T, name, method string) string {
	t.Helper()
	for _, l := range fixtureFrames(t, name) {
		var f struct {
			Method string `json:"method"`
		}
		if json.Unmarshal([]byte(l), &f) == nil && f.Method == method {
			return l
		}
	}
	t.Fatalf("%s carries no %s frame", name, method)
	return ""
}

// countOpens counts the fixture's `tool_call` frames — the calls the session
// really took. `tool_call_update` frames carry a call's progress and its close.
func countOpens(t *testing.T, name string) int {
	t.Helper()
	return countFrames(t, name, func(l string) bool {
		var f struct {
			Method string `json:"method"`
			Params struct {
				Update struct {
					SessionUpdate string `json:"sessionUpdate"`
				} `json:"update"`
			} `json:"params"`
		}
		return json.Unmarshal([]byte(l), &f) == nil &&
			f.Method == "session/update" &&
			f.Params.Update.SessionUpdate == "tool_call"
	})
}

// AC2, the production stop frame against the recorded bytes: the capture that
// reads the halt-stop recording names no permission ask (the auto-approving
// host asks nothing), reads the tool boundary the run took, and encodes as its
// stop the exact `session/cancel` frame the probe wrote and the host honored —
// the same session id, the same method, a notification with no id. The same
// recording proves the host's answer: the turn ended cancelled, one tool call
// ran, and the stop is written once per boundary.
func TestCaptureStopsTheProductionRunOnTheRecordedCancelFrame(t *testing.T) {
	captureLogTo(t)
	const name = "grok-acp-halt-stop-frames.jsonl"
	lines := fixtureFrames(t, name)
	cap := NewCapture(HostGrok)
	writeLines(t, cap, lines...)

	// The production host asks this client nothing: the ask leg is dead on this
	// transport, which is why the stop rides the cancel.
	if _, tool, asked := cap.CapturedPermissionRequest(); asked {
		t.Errorf("the recording carried a permission ask (%q), want none — the "+
			"production host auto-approves every tool call", tool)
	}
	if ts, named := cap.ToolBoundary(); !named || ts == "" {
		t.Errorf("ToolBoundary = %q/%v, want the recorded tool_call frame", ts, named)
	}
	if !cap.TurnEnded() {
		t.Error("the recording names no turn end, want the cancelled prompt response")
	}
	// The recording is the proof of the stop's effect: one tool call, the
	// cancel the client wrote, and a turn that answered cancelled.
	if n := countOpens(t, name); n != 1 {
		t.Errorf("tool calls = %d, want the one call the run got off before the cancel", n)
	}
	if n := countFrames(t, name, func(l string) bool {
		return strings.Contains(l, `"stopReason":"cancelled"`)
	}); n == 0 {
		t.Error("the recording names no cancelled turn end")
	}
	want := fixtureLine(t, name, "session/cancel")

	frame, ok := cap.CapturedToolStop("")
	if !ok {
		t.Fatal("CapturedToolStop = !ok, want the production stop frame")
	}
	if canonicalJSON(t, frame) != canonicalJSON(t, want) {
		t.Errorf("stop frame = %s, want the recorded frame %s", frame, want)
	}
	if strings.Contains(frame, `"id"`) {
		t.Errorf("the stop frame carries an id, want a notification: %s", frame)
	}
	if got := cap.SessionID(); !strings.Contains(frame, got) {
		t.Errorf("stop frame %s names no session id %q", frame, got)
	}
	// One stop per boundary: the leg writes the cancel once, not on every tick.
	cap.NoteToolStopSent()
	if _, ok := cap.CapturedToolStop(""); ok {
		t.Error("the stop leg encoded a second cancel for the same boundary")
	}
}

// AC2, the control recording: the same prompt with no cancel in it runs both
// tool calls and ends its turn on its own. This is the run the cancel leg is
// measured against — the boundary the capture reads is the call the halt stops,
// and nothing in the byte stream stopped that one.
func TestCaptureControlRecordingRanEveryToolCallItTook(t *testing.T) {
	captureLogTo(t)
	const name = "grok-acp-halt-run-control-frames.jsonl"
	lines := fixtureFrames(t, name)
	cap := NewCapture(HostGrok)
	writeLines(t, cap, lines...)

	if n := countOpens(t, name); n < 2 {
		t.Errorf("tool calls = %d, want the two calls the control run took", n)
	}
	if n := countFrames(t, name, func(l string) bool {
		return strings.Contains(l, `"method":"session/cancel"`) ||
			strings.Contains(l, `"method": "session/cancel"`)
	}); n != 0 {
		t.Errorf("the control recording carries %d cancel frames, want none", n)
	}
	if n := countFrames(t, name, func(l string) bool {
		return strings.Contains(l, `"stopReason":"end_turn"`)
	}); n == 0 {
		t.Error("the control run names no end_turn answer")
	}
	// The capture reads the boundary and can name the stop it would have sent —
	// the halt's leg is armed by the boundary alone, on every tick it is on.
	if _, ok := cap.CapturedToolStop(""); !ok {
		t.Error("CapturedToolStop = !ok on the control recording, want the stop frame")
	}
}

// AC2, the halt's clock: a boundary the stream carried before the halt stamp is
// not the call this halt stops — the halt card itself lands in a turn whose
// boundary is already in flight, and the leg waits for the work that follows.
func TestCapturedToolStopIgnoresTheBoundaryThatPrecedesTheHalt(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	writeLines(t, cap,
		`{"jsonrpc":"2.0","id":1,"result":{"sessionId":"s-1"}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-1",`+
			`"update":{"sessionUpdate":"tool_call","toolCallId":"c1"}}}`)
	if _, ok := cap.CapturedToolStop("2099-01-01T00:00:00Z"); ok {
		t.Error("the leg stopped a boundary that predates the halt stamp")
	}
	if _, ok := cap.CapturedToolStop(""); !ok {
		t.Error("CapturedToolStop = !ok with no halt stamp, want the armed stop")
	}
	// No session id named, no frame: the cancel names a session.
	other := NewCapture(HostGrok)
	writeLines(t, other, `{"jsonrpc":"2.0","method":"session/update","params":`+
		`{"update":{"sessionUpdate":"tool_call"}}}`)
	if _, named := other.ToolBoundary(); !named {
		t.Fatal("the boundary-less fixture names no tool boundary source")
	}
	if frame, ok := other.CapturedToolStop(""); ok {
		t.Errorf("a stream with no session id encoded %s, want no cancel to name", frame)
	}
}

// AC2, the id-0 ask (review 2): JSON-RPC id 0 is a legal request id — this very
// client sends its `initialize` as id 0 — so an ask answered with id 0 is a real
// ask the halted run must refuse. The open flag, not the id, is the sentinel.
func TestCaptureRefusesThePermissionAskCarriedOnIdZero(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	writeLines(t, cap,
		`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1}}`,
		`{"jsonrpc":"2.0","id":0,"result":{"agentCapabilities":{}}}`,
		`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":`+
			`{"toolCall":{"title":"git push origin master"}}}`)
	id, tool, asked := cap.CapturedPermissionRequest()
	if !asked || id != 0 || tool != "git push origin master" {
		t.Fatalf("CapturedPermissionRequest = %d/%q/%v, want the id-0 ask", id, tool, asked)
	}
	frame, ok := cap.PermissionRefusalFrame(id)
	if !ok {
		t.Fatal("PermissionRefusalFrame(0) = !ok, want the refusal of a legal id")
	}
	if !strings.Contains(canonicalJSON(t, frame), `"id":0`) {
		t.Errorf("refusal frame = %s, want it to echo id 0", frame)
	}
	cap.NotePermissionRefused(id)
	if _, _, asked := cap.CapturedPermissionRequest(); asked {
		t.Error("the refused id-0 ask is still open")
	}
	// A second id-0 ask re-opens the leg: the close keys on the flag.
	writeLines(t, cap, `{"jsonrpc":"2.0","id":0,"method":"session/request_permission",`+
		`"params":{"toolCall":{"title":"git tag v2.9.56"}}}`)
	if _, tool, asked := cap.CapturedPermissionRequest(); !asked || tool != "git tag v2.9.56" {
		t.Errorf("the second id-0 ask read %q/%v, want it open", tool, asked)
	}
	// A negative id is no ask, and no frame is encoded for one.
	writeLines(t, cap, `{"jsonrpc":"2.0","id":-1,"method":"session/request_permission",`+
		`"params":{"toolCall":{"title":"x"}}}`)
	if _, _, asked := cap.CapturedPermissionRequest(); asked {
		if _, tool, _ := cap.CapturedPermissionRequest(); tool == "x" {
			t.Error("a negative request id read as an ask")
		}
	}
	if _, ok := cap.PermissionRefusalFrame(-1); ok {
		t.Error("PermissionRefusalFrame(-1) encoded a frame for an illegal id")
	}
}
