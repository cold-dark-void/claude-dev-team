package hostadapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// fixtureFrames reads one recorded ACP frame fixture as its frame lines, in
// recording order.
func fixtureFrames(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s carries no frames", name)
	}
	return out
}

// The AC-1 tool-boundary decoder, frame by frame: the tool frame is the mid-turn
// boundary the client can read (SPEC-044 ### CDT-828 AC1) and every other frame
// in the recording names none.
func TestACPToolUpdateFrameNamesTheToolBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		want       bool
	}{
		{"tool_call", toolUpdateFrameLine("tool_call"), true},
		{"tool_call_update", toolUpdateFrameLine("tool_call_update"), true},
		{"agent_message_chunk", toolUpdateFrameLine("agent_message_chunk"), false},
		{"agent_thought_chunk", toolUpdateFrameLine("agent_thought_chunk"), false},
		{"user_message_chunk", toolUpdateFrameLine("user_message_chunk"), false},
		{"extension channel", `{"jsonrpc":"2.0","method":"_x.ai/session/update",` +
			`"params":{"update":{"sessionUpdate":"tool_call"}}}`, false},
		{"prompt response", `{"jsonrpc":"2.0","id":2,"result":{"stopReason":"end_turn"}}`, false},
		{"plain text", "not a frame", false},
	} {
		if got := acpwire.ToolBoundaryFrame(tc.line); got != tc.want {
			t.Errorf("%s: acpwire.ToolBoundaryFrame = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// toolUpdateFrameLine is one `session/update` notification carrying one
// sessionUpdate value.
func toolUpdateFrameLine(sessionUpdate string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":` +
		`"01a2702e-89f2-72a0-aac8-76e9fe74c6f3","update":{"sessionUpdate":"` +
		sessionUpdate + `"}}}`
}

// AC1/AC2 on the recorded long single turn (the S29 shape): the capture reads
// the boundary a mid-turn correction waits for off the tool frames, reads no
// turn end from a recording that names none, and answers a written frame only
// from the response that answers its request id.
func TestCaptureReadsTheToolBoundaryAndTheSteerAnswerOffTheRecordedLongTurn(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	lines := fixtureFrames(t, "grok-acp-long-turn-frames.jsonl")
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)

	// The prefix the recorded turn carried before its first tool: the handshake
	// answers, the premise, and its user message.
	writeLines(t, cap, lines[:7]...)
	if ts, named := cap.ToolBoundary(); !named {
		t.Fatal("the ACP capture reports no tool-boundary source")
	} else if ts != "" {
		t.Errorf("boundary before any tool frame = %q, want \"\"", ts)
	}
	if got := cap.TurnEndTS(); got != "" {
		t.Errorf("turn end before any end frame = %q, want \"\"", got)
	}
	if got, _ := cap.SteerAnswer(7); got != "" {
		t.Errorf("answer for a frame nothing answered = %q, want \"\"", got)
	}

	// The session takes its tools: the boundary is readable and the turn is
	// still open — the shape that ran 45 minutes without an end.
	writeLines(t, cap, lines[7:]...)
	ts, _ := cap.ToolBoundary()
	if ts == "" {
		t.Fatal("the recorded tool frames named no boundary")
	}
	if got := cap.TurnEndTS(); got != "" {
		t.Errorf("turn end on a recording with none = %q, want \"\"", got)
	}

	// The host answers the correction's own request id: the witness that the
	// session took the prompt.
	writeLines(t, cap, `{"jsonrpc":"2.0","id":7,"result":{"stopReason":"end_turn"}}`)
	if got, _ := cap.SteerAnswer(7); got == "" {
		t.Error("the prompt response answered nothing for the frame's request id")
	}

	// An id this client never wrote answers nothing; a JSON-RPC error answer
	// to an armed id records the host's refusal so the pair closes failed with
	// it (SPEC-057 CDT-855-C1 AC3).
	cap.NoteRequestID(8)
	cap.ArmSteerAnswer(8)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":99,"result":{"stopReason":"end_turn"}}`,
		`{"jsonrpc":"2.0","id":8,"error":{"code":-32603,"message":"session busy"}}`)
	if got, _ := cap.SteerAnswer(99); got != "" {
		t.Errorf("answer for an un-written id = %q, want \"\"", got)
	}
	if stamp, errText := cap.SteerAnswer(8); stamp == "" || !strings.Contains(errText, "session busy") {
		t.Errorf("error answer = (%q, %q), want the stamp and the host's message", stamp, errText)
	}
	// The route's own session frame answers under id 1, and a prompt frame can
	// reuse that id: an answer the writer never armed is no witness.
	if got, _ := cap.SteerAnswer(1); got != "" {
		t.Errorf("answer for the un-armed session frame's id = %q, want \"\"", got)
	}
	cap.ArmSteerAnswer(1)
	if got, _ := cap.SteerAnswer(1); got != "" {
		t.Errorf("answer cleared at the arm = %q, want \"\"", got)
	}
	writeLines(t, cap, `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`)
	if got, _ := cap.SteerAnswer(1); got == "" {
		t.Error("the armed id's answer recorded nothing")
	}
}

// AC1/AC3 on the recorded drain turn (the S30 shape): the drain turn the host
// self-started ends on its own `turn_completed` frame, and its open-phase frames
// are not an end. The ruling a parked run receives is injected at that end.
func TestCaptureReadsTheDrainTurnEndOffTheRecordedStream(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	lines := fixtureFrames(t, "grok-acp-drain-turn-frames.jsonl")

	// The premise's turn, answered on the transport: the turn is closed.
	writeLines(t, cap, lines[:7]...)
	premiseEnd := cap.TurnEndTS()
	if premiseEnd == "" {
		t.Fatal("the prompt response named no turn end")
	}

	// The host self-starts its drain turn: the backgrounded task, its wake,
	// and its tools. None of them ends the turn, so a ruling queued behind
	// them keeps waiting.
	writeLines(t, cap, lines[7:11]...)
	if got := cap.TurnEndTS(); got != premiseEnd {
		t.Errorf("turn end during the open drain turn = %q, want the premise's %q", got, premiseEnd)
	}
	if got, _ := cap.ToolBoundary(); got == "" {
		t.Error("the drain turn's tool frames named no boundary")
	}

	// The drain turn ends: that is the boundary the ruling is injected at. The
	// stamps are second precision, so the restamp reads through the decoder,
	// frame by frame, and the capture reading checks the stream lands a stamp.
	writeLines(t, cap, lines[11])
	if got := cap.TurnEndTS(); got == "" {
		t.Error("the drain turn's turn_completed named no turn end")
	}
	if !cap.TurnEnded() {
		t.Error("TurnEnded = false after the drain turn's end frame")
	}
	ends := specs[HostGrok].TurnEndFromLine
	for i, l := range lines[7:11] {
		if ends(l) {
			t.Errorf("drain frame %d names a turn end: %s", i+8, l)
		}
	}
	if !ends(lines[11]) {
		t.Errorf("the drain turn's end frame names no turn end: %s", lines[11])
	}

	// The host answers the ruling's prompt frame: the witness.
	cap.NoteRequestID(3)
	cap.ArmSteerAnswer(3)
	writeLines(t, cap, lines[12])
	if got, _ := cap.SteerAnswer(3); got == "" {
		t.Error("the ruling's prompt response answered nothing for its request id")
	}
}

// A host whose spec names no tool frame reports no boundary source at all: the
// queue's gate fails open on that transport and the write stays the delivery
// the host's probe proved (P-CC-C, P-OMP-C-C).
//
// SPEC-044 ### CDT-882 AC1/AC3 moved Claude Code and omp out of this set: the
// halt probes recorded their tool frames (`tool_use` on stream-json,
// `tool_execution_start` on RPC), so both now name a boundary
// (TestCaptureStopsTheClaudeCodeRunOnTheRecordedCancelFrame,
// TestCaptureStopsTheOmpRunOnTheRecordedCancelFrame). mini-swe — the
// documentation-only host — and any host outside the closed set stay the
// silent shape this test pins.
func TestToolBoundaryIsSilentForAHostWithNoToolFrame(t *testing.T) {
	captureLogTo(t)
	for _, host := range []Host{HostMiniSwe, Host("stranger")} {
		cap := NewCapture(host)
		writeLines(t, cap, `{"type":"tool_use","name":"Bash"}`, "plain text")
		if _, named := cap.ToolBoundary(); named {
			t.Errorf("%s: tool boundary source = true, want false", host)
		}
	}
}
