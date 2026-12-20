package hostwire

import "testing"

// TestCancelFramesAreTheRecordedBytes pins the two cancel frames to the exact
// bytes the 2026-12-20 probes sent (SPEC-044 ### CDT-882 AC2/AC4):
// P-CC-HALT-1's `control_request` interrupt and P-OMP-HALT-1's RPC `abort`.
// Both transports are addressed by the stream, so the frames name no session.
func TestCancelFramesAreTheRecordedBytes(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"claude-code interrupt", StreamJSONInterruptFrame(""),
			`{"type":"control_request","request_id":"chiefd-halt-cancel","request":{"subtype":"interrupt"}}`},
		{"omp abort", OmpAbortFrame(""),
			`{"id":"chiefd-halt-abort","type":"abort"}`},
	} {
		if tc.got != tc.want {
			t.Errorf("%s frame = %s, want %s", tc.name, tc.got, tc.want)
		}
	}
}

// TestBoundaryAndTurnEndReadTheRecordedShapes reads the boundary and turn-end
// shapes off the frames the probes recorded, including the cancellation marker
// each route carries beside its turn-end frame.
func TestBoundaryAndTurnEndReadTheRecordedShapes(t *testing.T) {
	ccTool := `{"type":"assistant","message":{"content":[{"type":"tool_use",` +
		`"id":"toolu_vrtx_017X","name":"Bash"}]}}`
	if ids := StreamJSONToolCallIDs(ccTool); len(ids) != 1 || ids[0] != "toolu_vrtx_017X" {
		t.Errorf("stream-json boundary ids = %v, want [toolu_vrtx_017X]", ids)
	}
	if !StreamJSONToolBoundary(ccTool) {
		t.Error("stream-json boundary = false, want the assistant tool_use frame to name one")
	}
	if StreamJSONToolBoundary(`{"type":"assistant","message":{"content":` +
		`[{"type":"text","text":"done"}]}}`) {
		t.Error("stream-json boundary = true on a text-only answer, want none")
	}
	for _, tc := range []struct{ line, wantReason string }{
		{`{"type":"result","subtype":"success","terminal_reason":"completed"}`, "completed"},
		{`{"type":"result","is_error":true,"terminal_reason":"aborted_tools"}`, "aborted_tools"},
	} {
		ended, reason := StreamJSONTurnEndReason(tc.line)
		if !ended || reason != tc.wantReason {
			t.Errorf("stream-json turn end = (%v, %q), want (true, %q)", ended, reason, tc.wantReason)
		}
	}
	if ended, reason := StreamJSONTurnEndReason(`{"type":"system","subtype":"init"}`); ended || reason != "" {
		t.Errorf("stream-json turn end = (%v, %q) on an init frame, want (false, \"\")", ended, reason)
	}

	ompTool := `{"type":"tool_execution_start","toolCallId":"call_91","toolName":"bash"}`
	if !OmpToolBoundary(ompTool) {
		t.Error("omp boundary = false, want tool_execution_start to name one")
	}
	if id := OmpToolCallID(ompTool); id != "call_91" {
		t.Errorf("omp boundary call id = %q, want call_91", id)
	}
	if OmpToolBoundary(`{"type":"turn_end"}`) || OmpToolCallID(`{"type":"tool_execution_end"}`) != "" {
		t.Error("omp boundary read on a non-boundary frame, want none")
	}
	for _, tc := range []struct{ line, wantStatus string }{
		{`{"type":"prompt_result","id":"p1","status":"completed"}`, "completed"},
		{`{"type":"prompt_result","id":"p1","status":"aborted","sessionSettled":true}`, "aborted"},
	} {
		ended, status := OmpTurnEndStatus(tc.line)
		if !ended || status != tc.wantStatus {
			t.Errorf("omp turn end = (%v, %q), want (true, %q)", ended, status, tc.wantStatus)
		}
	}
	if ended, status := OmpTurnEndStatus(`{"type":"session_settled"}`); ended || status != "" {
		t.Errorf("omp turn end = (%v, %q) on a settle frame, want (false, \"\")", ended, status)
	}
}
