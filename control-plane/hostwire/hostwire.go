// Package hostwire holds the frame shapes of the two probe-proven host control
// streams outside ACP: Claude Code's stream-json route and omp's RPC route
// (SPEC-044 ### CDT-882 AC1–AC4). It is a leaf package — no imports beyond the
// standard library — so the host adapter, which owns the capture, and the agent
// package, which owns the runner's supervise leg, both read and write the same
// frames (the hostadapter → agent direction forbids the reverse import).
//
// Every shape here is recorded, not assumed: probe P-CC-HALT-1 (claude 2.1.352,
// probed 2026-12-20) in
// hostadapter/testdata/claude-code-halt-stop-frames.jsonl with its no-cancel
// control recording, and probe P-OMP-HALT-1 (omp/19.8.3, probed 2026-12-20) in
// hostadapter/testdata/omp-halt-stop-frames.jsonl with its control recording.
// hostadapter's fixture tests read the recordings through these shapes
// (TestCaptureStopsTheClaudeCodeRunOnTheRecordedCancelFrame,
// TestCaptureStopsTheOmpRunOnTheRecordedCancelFrame); a host with no recording
// of a frame that both interrupts the in-flight turn and suppresses its next
// tool call has no shape here and its adapter spec stays inert.
package hostwire

import (
	"encoding/json"
	"strings"
)

// The frame types of the two routes, as the probes recorded them.
const (
	streamJSONAssistantType = "assistant"
	streamJSONResultType    = "result"
	streamJSONToolUseType   = "tool_use"
	ompToolStartType        = "tool_execution_start"
	ompPromptResultType     = "prompt_result"
	ompAgentEndType         = "agent_end"
	ompAgentStartType       = "agent_start"
	ompTurnStartType        = "turn_start"
)

// StreamJSONToolCallIDs is Claude Code's tool boundary on the stream-json route
// (SPEC-044 ### CDT-882 AC1, probe P-CC-HALT-1): the ids of the `tool_use`
// blocks of the assistant message event the session streams as it takes a call.
// A text-only assistant answer, and every other frame, names no boundary and
// answers no ids.
func StreamJSONToolCallIDs(line string) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return nil
	}
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil || frame.Type != streamJSONAssistantType {
		return nil
	}
	var ids []string
	for _, b := range frame.Message.Content {
		if b.Type == streamJSONToolUseType {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// StreamJSONToolBoundary reports the frame the session streams as it takes a
// call (SPEC-044 ### CDT-882 AC1, probe P-CC-HALT-1).
func StreamJSONToolBoundary(line string) bool {
	return len(StreamJSONToolCallIDs(line)) > 0
}

// StreamJSONTurnEndReason is Claude Code's ended turn: the `result` event the
// route streams when the session's turn answers, and the `terminal_reason`
// beside it (SPEC-044 ### CDT-882 AC1, probe P-CC-HALT-1). The probe recorded it
// twice — `terminal_reason: "aborted_tools"` for the turn its interrupt cut,
// `"completed"` for the control turn that ran to its own end — so the frame
// names the end and the reason names which kind.
func StreamJSONTurnEndReason(line string) (bool, string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false, ""
	}
	var frame struct {
		Type           string `json:"type"`
		TerminalReason string `json:"terminal_reason"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil || frame.Type != streamJSONResultType {
		return false, ""
	}
	return true, frame.TerminalReason
}

// StreamJSONTurnEnd reports Claude Code's ended turn (SPEC-044 ### CDT-882 AC1).
func StreamJSONTurnEnd(line string) bool {
	ended, _ := StreamJSONTurnEndReason(line)
	return ended
}

// streamJSONInterrupt is the cancel frame's shape: a control_request whose
// request carries subtype `interrupt`. The field order is the frame's byte
// order.
type streamJSONInterrupt struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype string `json:"subtype"`
	} `json:"request"`
}

// StreamJSONInterruptFrame is the client's cancel of the session's running turn
// on the stream-json route (SPEC-044 ### CDT-882 AC2, probe P-CC-HALT-1,
// claude 2.1.352, probed 2026-12-20,
// testdata/claude-code-halt-stop-frames.jsonl): a `control_request` whose
// request carries subtype `interrupt`. Sent 2 s into the session's first tool
// call it answers the turn — the in-flight call returns as stopped, the host
// answers the request
// {"response":{"subtype":"success","request_id":…,"response":{"still_queued":[]}}},
// and the turn closes on a `result` frame with `terminal_reason:
// "aborted_tools"` — and the session's next tool call is never issued, where the
// control run (the same prompt, no cancel) ran both calls and closed on
// `terminal_reason: "completed"`. The frame names no session: the stream IS the
// session, so hostadapter.spec.TurnCancelFrameNeedsSession is false on this spec
// and the sessionID argument is unused.
func StreamJSONInterruptFrame(sessionID string) string {
	var frame streamJSONInterrupt
	frame.Type = "control_request"
	frame.RequestID = "chiefd-halt-cancel"
	frame.Request.Subtype = "interrupt"
	out, err := json.Marshal(frame)
	if err != nil {
		return ""
	}
	return string(out)
}

// OmpToolCallID is omp's tool boundary on the RPC route (SPEC-044 ### CDT-882
// AC3, probe P-OMP-HALT-1): the call id of the `tool_execution_start` event the
// session streams as it takes a call. Any other frame answers no id.
func OmpToolCallID(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var frame struct {
		Type       string `json:"type"`
		ToolCallID string `json:"toolCallId"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil || frame.Type != ompToolStartType {
		return ""
	}
	return frame.ToolCallID
}

// OmpToolBoundary reports the frame the session streams as it takes a call
// (SPEC-044 ### CDT-882 AC3, probe P-OMP-HALT-1). The event names the boundary
// whether or not it carries its call id.
func OmpToolBoundary(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	return frame.Type == ompToolStartType
}

// OmpTurnEndStatus is omp's ended turn on the RPC route: the `prompt_result`
// event that answers the prompt, and its `status` (SPEC-044 ### CDT-882 AC3,
// probe P-OMP-HALT-1). The recording shows the aborted turn answering
// `status: "aborted"` and the control turn answering `status: "completed"`, so
// the frame names the end and the status names which kind.
func OmpTurnEndStatus(line string) (bool, string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false, ""
	}
	var frame struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil || frame.Type != ompPromptResultType {
		return false, ""
	}
	return true, frame.Status
}

func ompFrameType(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var frame struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return ""
	}
	return frame.Type
}

// OmpTurnEnd reports omp's ended turn (SPEC-044 ### CDT-882 AC3 and ### CDT-952
// AC1). prompt_result answers a prompt start; agent_end answers every agent
// turn, including a steer start that emits no prompt_result. turn_end is an
// intermediate frame and is deliberately not terminal.
func OmpTurnEnd(line string) bool {
	if ended, _ := OmpTurnEndStatus(line); ended {
		return true
	}
	return ompFrameType(line) == ompAgentEndType
}

// OmpTurnBegin reports the start of an omp agent turn. The capture uses it to
// close the previous turn's idle reading before the next agent_end arrives.
func OmpTurnBegin(line string) bool {
	frameType := ompFrameType(line)
	return frameType == ompAgentStartType || frameType == ompTurnStartType
}

// ompAbort is the cancel command's shape: the RPC `abort` command. The field
// order is the frame's byte order.
type ompAbort struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// OmpAbortFrame is the client's cancel of the session's running turn on the RPC
// route (SPEC-044 ### CDT-882 AC4, probe P-OMP-HALT-1, omp/19.8.3, probed
// 2026-12-20, testdata/omp-halt-stop-frames.jsonl): the RPC `abort` command. Sent
// 2 s into the session's first tool call it stops the turn in flight — the
// in-flight call closes, the host answers the command
// {"id":…,"type":"response","command":"abort","success":true}, and the turn
// closes on `prompt_result` with `status: "aborted"` and `session_settled` — and
// the session's next tool call is never issued, where the control run (the same
// prompt, no abort) ran both calls and closed on `status: "completed"`. The
// command names no session: the RPC stream carries no session frame at all, so
// hostadapter.spec.TurnCancelFrameNeedsSession is false on this spec and the
// sessionID argument is unused.
func OmpAbortFrame(sessionID string) string {
	out, err := json.Marshal(ompAbort{ID: "chiefd-halt-abort", Type: "abort"})
	if err != nil {
		return ""
	}
	return string(out)
}
