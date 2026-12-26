// Package acpwire holds the ACP wire-frame decoders the host adapter and the
// shim share: the boundary frames of Grok's session stream (SPEC-058 AC1/AC2).
// It is a leaf package — no imports beyond the standard library — so the shim
// can decode the runner's stdout without importing the host adapter (the
// hostadapter → agent → shim direction).
package acpwire

import (
	"encoding/json"
	"strings"
)

// TurnEndChannel is the ACP extension channel the Grok host streams its
// session lifecycle on, and TurnEndUpdate names the ended turn on it
// (SPEC-044 CDT-812 AC1c, verified live in the recorded streams of the
// CDT-717-r2, CDT-741, and CDT-810 runs: one turn_completed frame per turn the
// session ended, carrying its stop_reason, usage, and elapsed time).
const (
	TurnEndChannel = "_x.ai/session/update"
	TurnEndUpdate  = "turn_completed"
)

// The ACP session frame methods: the start's `session/new` (probe P-GK-ACP-1)
// and the resume's `session/load` (probe P-GK-ACP-4). They are the closed set of
// routes a spawn rides, and the wire method strings the client's handshake
// writes — so every consumer that names the route a run rode reads them here:
// the adapter's frames, the agent's reload bound and refusal names, and the halt
// detail that quotes the route (SPEC-044 CDT-807 AC1, ### CDT-889 AC1).
const (
	SessionNewFrame  = "session/new"
	SessionLoadFrame = "session/load"
)

// ToolCallOpen and ToolCallUpdate name the tool frames of the ACP transport's
// `session/update` stream (SPEC-044 CDT-828 AC1): the frame that opens one tool
// call and the frames that carry its progress and its close. They are the
// mid-turn boundary the client reads — 219 tool_call frames and 437
// tool_call_update frames ride the single turn of the recorded S29 session.
const (
	ToolCallOpen   = "tool_call"
	ToolCallUpdate = "tool_call_update"
)

// TurnEndFrame is Grok's turn-end source, and it reads the ended turn off the
// frame of the stream the run's capture actually rides:
//
//   - the session/prompt response (SPEC-044 CDT-812 AC1c arm (c2), as amended
//     by CDT-823). ACP v1 ends a turn by answering the client's prompt request,
//     and that response carries a required stopReason; the wire envelope is
//     JSON-RPC (probe P-GK-ACP-1's transcript is jsonrpc "2.0" throughout) with
//     the id the client sent. A response with a stopReason and no method is no
//     other frame: the session/new answer carries a session id, the initialize
//     answer a protocol version, and a refusal carries no result. This is the
//     frame a live ACP run's stdout carries.
//   - the extension channel's turn_completed notification
//     (TurnEndChannel/TurnEndUpdate) — arm (c1) — the frame the CDT-812
//     AC4 fixtures were read from. It carries the recorder's own envelope
//     (timestamp, timestamp_us, _meta.eventId) and no jsonrpc key, so it is the
//     session recorder's stream, not the transport's: reading it alone left
//     every chief-routed Grok run's shipped close leg silent, because Capture
//     only ever sees the child's stdout (the CDT-819, CDT-814, and CDT-822 runs
//     each ran to an operator stop with the leg refusing).
//
// Every other frame — an agent-message chunk, a tool update, a hook_execution
// frame on the same channel, a response with no stopReason — names no ended turn.
func TurnEndFrame(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Result *struct {
			StopReason string `json:"stopReason"`
		} `json:"result"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	if frame.Method == "" && frame.ID != nil && frame.Result != nil &&
		frame.Result.StopReason != "" {
		return true
	}
	return frame.Method == TurnEndChannel &&
		frame.Params.Update.SessionUpdate == TurnEndUpdate
}

// CompletedTurnFrame reports the turn-end frames that ended normally. The
// legacy TurnEndFrame also names cancelled turns; the additive completed-turn
// correction gate must distinguish them without changing that legacy reading.
func CompletedTurnFrame(line string) bool {
	if !TurnEndFrame(line) {
		return false
	}
	var frame struct {
		Result *struct {
			StopReason string `json:"stopReason"`
		} `json:"result"`
		Params struct {
			Update struct {
				StopReason string `json:"stop_reason"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &frame) != nil {
		return false
	}
	if frame.Result != nil {
		return frame.Result.StopReason == "end_turn"
	}
	return frame.Params.Update.StopReason == "" ||
		frame.Params.Update.StopReason == "end_turn"
}

// ToolBoundaryFrame is Grok's tool boundary on the ACP transport (SPEC-044
// CDT-828 AC1): the `session/update` notification that names a tool the session
// is taking — `tool_call` opens one, `tool_call_update` carries its progress and
// its close. The live S29 recording of the run that ran one turn from 16:13:48Z
// to 16:59:10Z carries 219 tool_call frames and 437 tool_call_update frames
// inside that single turn, so the tool boundary is the boundary the client can
// read mid-turn; the prompt-response stopReason (TurnEndFrame) is the only
// turn-scoped one.
//
// Every other frame — a message chunk, a thought chunk, the user message, an
// extension-channel frame, a response — names no tool boundary.
func ToolBoundaryFrame(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	return frame.Method == "session/update" &&
		(frame.Params.Update.SessionUpdate == ToolCallUpdate ||
			frame.Params.Update.SessionUpdate == ToolCallOpen)
}
