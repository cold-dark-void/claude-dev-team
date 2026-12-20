package hostadapter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostwire"
)

// SPEC-044 ### CDT-882: the cancel seams of the Claude Code and omp transports,
// proven against recorded bytes from live probes of the argv chiefd really
// starts (`claude -p --verbose --input-format stream-json --output-format
// stream-json --include-hook-events --replay-user-messages`, probe
// P-CC-HALT-1, claude 2.1.352, and `omp --mode rpc`, probe P-OMP-HALT-1,
// omp/19.8.3, both 2026-12-20).
//
// Each host has two recordings of the SAME prompt — "two bash tool calls, the
// first `sleep 20`, the second `touch second-ran`" — one where this client's
// cancel frame went in 2 s into the first call and one with no cancel at all.
// The stop recordings are the proof of the seam: the in-flight call returns as
// stopped, the turn closes cancelled, and the second call never appears. The
// control recordings are the proof the fixture is not vacuous: both calls ran
// there, so it was the frame that stopped the work.

// frameOfType counts the fixture lines whose top-level `type` is t.
func frameOfType(t *testing.T, name, typ string) int {
	t.Helper()
	return countFrames(t, name, func(l string) bool {
		var f struct {
			Type string `json:"type"`
		}
		return json.Unmarshal([]byte(l), &f) == nil && f.Type == typ
	})
}

// fixtureFrameOfType answers the one fixture line whose top-level `type` is t.
func fixtureFrameOfType(t *testing.T, name, typ string) string {
	t.Helper()
	for _, l := range fixtureFrames(t, name) {
		var f struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(l), &f) == nil && f.Type == typ {
			return l
		}
	}
	t.Fatalf("%s carries no %s frame", name, typ)
	return ""
}

// jsonField answers one top-level string field of one frame line.
func jsonField(t *testing.T, line, field string) string {
	t.Helper()
	var f map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &f) != nil {
		t.Fatalf("frame is not a JSON object: %q", line)
	}
	raw, ok := f[field]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// AC1/AC2 on Claude Code's stream-json route, the production stop frame against
// the recorded bytes: the capture that reads the halt-stop recording reads the
// `tool_use` boundary the run took and the `result` frame the cancelled turn
// closed on, and encodes as its stop the `control_request` interrupt the probe
// wrote and the host honored — the frame carries a request id of the client's
// choosing (the answer echoes it) and a request whose subtype is `interrupt`.
// The recording is the proof of the effect: one tool call, an interrupt the host
// answered `success`, a turn that closed `aborted_tools`, and no second call.
func TestCaptureStopsTheClaudeCodeRunOnTheRecordedCancelFrame(t *testing.T) {
	captureLogTo(t)
	const name = "claude-code-halt-stop-frames.jsonl"
	cap := NewCapture(HostClaudeCode)
	writeLines(t, cap, fixtureFrames(t, name)...)

	if ts, named := cap.ToolBoundary(); !named || ts == "" {
		t.Errorf("ToolBoundary = %q/%v, want the recorded tool_use frame", ts, named)
	}
	if !cap.TurnEnded() {
		t.Error("the recording names no turn end, want the result frame")
	}
	if n := countCCBoundaries(t, name); n != 1 {
		t.Errorf("tool boundaries = %d, want the one call the run got off before the interrupt", n)
	}
	if s := jsonField(t, fixtureFrameOfType(t, name, "result"), "terminal_reason"); s != "aborted_tools" {
		t.Errorf("the cancelled turn closed %q, want aborted_tools", s)
	}

	frame, ok := cap.CapturedToolStop("")
	if !ok {
		t.Fatal("CapturedToolStop = !ok, want the production stop frame")
	}
	want := fixtureFrameOfType(t, name, "control_request")
	var got, rec struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal([]byte(canonicalJSON(t, frame)), &got) != nil {
		t.Fatalf("the stop frame is not JSON: %s", frame)
	}
	if json.Unmarshal([]byte(canonicalJSON(t, want)), &rec) != nil {
		t.Fatalf("the recorded frame is not JSON: %s", want)
	}
	if got.Type != rec.Type || got.Request.Subtype != rec.Request.Subtype {
		t.Errorf("stop frame = %s, want a %s whose request subtype is %q",
			frame, rec.Type, rec.Request.Subtype)
	}
	if got.RequestID == "" {
		t.Errorf("stop frame %s carries no request id, want the id the host echoes", frame)
	}
	// The host answered the probe's request: the recording carries the response
	// naming the request id it answers, which is why the id is the client's.
	resp := fixtureFrameOfType(t, name, "control_response")
	if s := jsonField(t, resp, "response"); !strings.Contains(s, `"request_id":"`+rec.RequestID+`"`) {
		t.Errorf("the recorded control_response %s echoes no request id", resp)
	}
	// The frame names no session: the stream IS the session (AC2,
	// TurnCancelFrameNeedsSession false).
	if strings.Contains(canonicalJSON(t, frame), "session_id") {
		t.Errorf("stop frame %s names a session id, want a frame addressed by the stream", frame)
	}
	// One stop per boundary: the leg writes the interrupt once, not every tick.
	cap.NoteToolStopSent()
	if _, ok := cap.CapturedToolStop(""); ok {
		t.Error("the stop leg encoded a second interrupt for the same boundary")
	}
}

// AC1, Claude Code's control recording: the same prompt with no interrupt in it
// takes both tool calls and closes its turn completed. This is the run the
// interrupt is measured against, and the fixture's non-vacuity proof.
func TestCaptureClaudeCodeControlRecordingRanEveryToolCallItTook(t *testing.T) {
	captureLogTo(t)
	const name = "claude-code-halt-run-control-frames.jsonl"
	cap := NewCapture(HostClaudeCode)
	writeLines(t, cap, fixtureFrames(t, name)...)

	if n := countCCBoundaries(t, name); n != 2 {
		t.Errorf("tool boundaries = %d, want the two calls the control run took", n)
	}
	if n := frameOfType(t, name, "control_request"); n != 0 {
		t.Errorf("the control recording carries %d control_request frames, want none", n)
	}
	if s := jsonField(t, fixtureFrameOfType(t, name, "result"), "terminal_reason"); s != "completed" {
		t.Errorf("the control run closed %q, want completed", s)
	}
	if _, ok := cap.CapturedToolStop(""); !ok {
		t.Error("CapturedToolStop = !ok on the control recording, want the stop frame")
	}
}

// AC3/AC4 on omp's RPC route, the production stop frame against the recorded
// bytes: the capture reads the `tool_execution_start` boundary and the
// `prompt_result` the aborted turn closed on, and encodes as its stop the RPC
// `abort` command the probe wrote and the host answered
// `{"command":"abort","success":true}`. The recording carries no session frame
// at all — the RPC stream never names an id — so the leg fires with the
// capture's empty id: the command is addressed by the stream.
func TestCaptureStopsTheOmpRunOnTheRecordedCancelFrame(t *testing.T) {
	captureLogTo(t)
	const name = "omp-halt-stop-frames.jsonl"
	cap := NewCapture(HostOmp)
	writeLines(t, cap, fixtureFrames(t, name)...)

	if ts, named := cap.ToolBoundary(); !named || ts == "" {
		t.Errorf("ToolBoundary = %q/%v, want the recorded tool_execution_start frame", ts, named)
	}
	if !cap.TurnEnded() {
		t.Error("the recording names no turn end, want the prompt_result frame")
	}
	if n := frameOfType(t, name, "tool_execution_start"); n != 1 {
		t.Errorf("tool boundaries = %d, want the one call the run got off before the abort", n)
	}
	if got := cap.SessionID(); got != "" {
		t.Errorf("SessionID = %q, want the empty id — the RPC stream names no session frame", got)
	}
	if s := jsonField(t, fixtureFrameOfType(t, name, "prompt_result"), "status"); s != "aborted" {
		t.Errorf("the aborted turn answered %q, want aborted", s)
	}
	if n := frameOfType(t, name, "session_settled"); n == 0 {
		t.Error("the recording names no session_settled frame")
	}

	frame, ok := cap.CapturedToolStop("")
	if !ok {
		t.Fatal("CapturedToolStop = !ok, want the production stop frame (the route names no session)")
	}
	want := fixtureFrameOfType(t, name, "abort")
	if canonicalJSON(t, frame) == "" {
		t.Fatalf("the stop frame is not JSON: %s", frame)
	}
	if got, rec := jsonField(t, canonicalJSON(t, frame), "type"), jsonField(t, want, "type"); got != rec {
		t.Errorf("stop frame = %s, want a %s command", frame, rec)
	}
	if id := jsonField(t, canonicalJSON(t, frame), "id"); id == "" {
		t.Errorf("stop frame %s carries no command id, want the id the host echoes", frame)
	}
	// The host answered the probe's command: the recording's response names the
	// command it answers, so the id is the client's to pick.
	var resp string
	for _, l := range fixtureFrames(t, name) {
		if jsonField(t, l, "command") == "abort" {
			resp = l
		}
	}
	if resp == "" {
		t.Fatal("the recording carries no response answering the abort command")
	}
	if s := jsonField(t, resp, "success"); s != "true" {
		t.Errorf("the abort response = %s, want success true", resp)
	}
	// One stop per boundary.
	cap.NoteToolStopSent()
	if _, ok := cap.CapturedToolStop(""); ok {
		t.Error("the stop leg encoded a second abort for the same boundary")
	}
}

// AC3, omp's control recording: the same prompt with no abort in it takes both
// tool calls and closes its turn completed. The fixture's non-vacuity proof.
func TestCaptureOmpControlRecordingRanEveryToolCallItTook(t *testing.T) {
	captureLogTo(t)
	const name = "omp-halt-run-control-frames.jsonl"
	cap := NewCapture(HostOmp)
	writeLines(t, cap, fixtureFrames(t, name)...)

	if n := frameOfType(t, name, "tool_execution_start"); n != 2 {
		t.Errorf("tool boundaries = %d, want the two calls the control run took", n)
	}
	if n := frameOfType(t, name, "abort"); n != 0 {
		t.Errorf("the control recording carries %d abort frames, want none", n)
	}
	if s := jsonField(t, fixtureFrameOfType(t, name, "prompt_result"), "status"); s != "completed" {
		t.Errorf("the control run answered %q, want completed", s)
	}
	if _, ok := cap.CapturedToolStop(""); !ok {
		t.Error("CapturedToolStop = !ok on the control recording, want the stop frame")
	}
}

// AC2/AC4, the halt's clock on the two new routes: a boundary the stream carried
// before the halt stamp is not the call this halt stops.
func TestCapturedToolStopIgnoresTheProbedBoundaryThatPrecedesTheHalt(t *testing.T) {
	captureLogTo(t)
	for _, tc := range []struct {
		host     Host
		session  string
		boundary string
	}{
		{HostClaudeCode,
			`{"type":"system","subtype":"init","session_id":"s-cc-1"}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}`},
		{HostOmp, "",
			`{"type":"tool_execution_start","toolCallId":"c1","name":"bash"}`},
	} {
		cap := NewCapture(tc.host)
		lines := []string{}
		if tc.session != "" {
			lines = append(lines, tc.session)
		}
		lines = append(lines, tc.boundary)
		writeLines(t, cap, lines...)
		if _, named := cap.ToolBoundary(); !named {
			t.Fatalf("%s: the boundary frame names no tool boundary source", tc.host)
		}
		if _, ok := cap.CapturedToolStop("2099-01-01T00:00:00Z"); ok {
			t.Errorf("%s: the leg stopped a boundary that predates the halt stamp", tc.host)
		}
		if _, ok := cap.CapturedToolStop(""); !ok {
			t.Errorf("%s: CapturedToolStop = !ok with no halt stamp, want the armed stop", tc.host)
		}
	}
}

// AC2/AC4, the addressability rule: the Grok cancel names the session it
// addresses, so a stream with no captured id encodes nothing. The two probed
// routes address the stream they ride, so they fire with no id at all.
func TestTurnCancelFrameNeedsSessionGatesTheUnaddressedStream(t *testing.T) {
	captureLogTo(t)
	grok := NewCapture(HostGrok)
	writeLines(t, grok, `{"jsonrpc":"2.0","method":"session/update","params":`+
		`{"update":{"sessionUpdate":"tool_call"}}}`)
	if frame, ok := grok.CapturedToolStop(""); ok {
		t.Errorf("a Grok stream with no session id encoded %s, want no cancel to name", frame)
	}
	if !specs[HostGrok].TurnCancelFrameNeedsSession {
		t.Error("HostGrok.TurnCancelFrameNeedsSession = false, want true — session/cancel names params.sessionId")
	}
	for _, h := range []Host{HostClaudeCode, HostOmp} {
		if specs[h].TurnCancelFrameNeedsSession {
			t.Errorf("%s.TurnCancelFrameNeedsSession = true, want false — the frame is addressed by its stream", h)
		}
	}
}

// SPEC-058 AC1: the two probed routes name both frames the idle reading is made
// of, so the reading is named there — the recordings end on a turn-end frame
// with nothing after it, and a decoded tool frame clears it.
func TestCdt882IdleIsNamedOnTheProbedTransports(t *testing.T) {
	captureLogTo(t)
	cc := NewCapture(HostClaudeCode)
	writeLines(t, cc,
		`{"type":"system","subtype":"init","session_id":"s-cc-1"}`,
		`{"type":"result","subtype":"success","terminal_reason":"completed"}`)
	if idle, named := cc.Idle(); !idle || !named {
		t.Errorf("claude-code idle = (%v,%v), want (true,true)", idle, named)
	}
	writeLines(t, cc, `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}`)
	if idle, named := cc.Idle(); idle || !named {
		t.Errorf("claude-code idle after a tool frame = (%v,%v), want (false,true)", idle, named)
	}
	omp := NewCapture(HostOmp)
	writeLines(t, omp, `{"type":"prompt_result","id":"p1","status":"completed"}`)
	if idle, named := omp.Idle(); !idle || !named {
		t.Errorf("omp idle = (%v,%v), want (true,true)", idle, named)
	}
}

// AC5, the proven-set gate: exactly the hosts with a recorded, honored cancel
// frame carry one. Every other host in the closed set — mini-swe, the
// documentation-only host — keeps its spec inert: no cancel frame, so the
// halt's stop leg writes nothing there, and the run parks with its session
// untouched. No unproven seam is built.
func TestHostsOutsideTheProvenSetCarryNoCancelFrame(t *testing.T) {
	captureLogTo(t)
	proven := map[Host]bool{HostGrok: true, HostClaudeCode: true, HostOmp: true}
	for _, h := range append(append([]Host{}, Hosts...), Host("stranger")) {
		sp := specs[h]
		if proven[h] {
			if sp.TurnCancelFrame == nil {
				t.Errorf("%s: TurnCancelFrame = nil, want the probe-proven frame", h)
			}
			continue
		}
		if sp.TurnCancelFrame != nil {
			t.Errorf("%s: TurnCancelFrame is set with no probe fixture behind it — the inert host must stay inert", h)
		}
		cap := NewCapture(h)
		writeLines(t, cap,
			`{"type":"system","subtype":"init","session_id":"s-inert"}`,
			`{"type":"tool_use","name":"Bash"}`,
			`{"type":"tool_execution_start","toolCallId":"c1"}`,
			`{"jsonrpc":"2.0","method":"session/update","params":`+
				`{"update":{"sessionUpdate":"tool_call"}}}`)
		if frame, ok := cap.CapturedToolStop(""); ok {
			t.Errorf("%s: the inert host encoded %s, want no frame", h, frame)
		}
	}
}

// countCCBoundaries counts the fixture's tool boundaries as the production
// decoder reads them.
func countCCBoundaries(t *testing.T, name string) int {
	t.Helper()
	return countFrames(t, name, hostwire.StreamJSONToolBoundary)
}
