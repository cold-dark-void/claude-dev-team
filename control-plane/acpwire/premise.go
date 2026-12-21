package acpwire

import (
	"encoding/json"
	"strings"
)

// The premise turn-begin channel of the ACP transport (SPEC-044 ### CDT-884).
//
// Probe P-GK-PREMISE (grok 1.0.116 (d45bc0d81417), probed 2026-12-20, recorded
// transcript `hostadapter/testdata/grok-acp-premise-frames.jsonl`, with the
// host's own side of the same run in `grok-acp-premise-host-events.jsonl`) names
// the two frames the premise's delivery is measured against:
//
//   - `_x.ai/mcp_initialized` — the notification the agent streams when its MCP
//     servers have finished initializing. The host journals the same moment as
//     `mcp_init_completed` in `~/.grok/sessions/<cwd>/<sessionId>/events.jsonl`,
//     which is where the read-only CDT-880/CDT-872/CDT-884 sessions show it
//     landing minutes after the first `session/prompt` was already answered.
//     Its precursors (`_x.ai/mcp/init_progress`, `_x.ai/mcp/server_status`,
//     `_x.ai/mcp/servers_updated`) name progress, never completion: the probe
//     recorded `init_progress` with `connected: 0` before the answer frame.
//   - `session/update` / `session_info_update` — the frame the agent streams when
//     a real model turn has begun: the probe's two model turns (the plain prompt
//     and the namespaced premise prompt) each streamed it 2–3 s into the turn,
//     carrying the title the model derived from the prompt, and the host's
//     `events.jsonl` shows `turn_started` (`turn_number: 0`) behind it.
//
// `turn_started` itself is NOT an ACP frame — the probe recorded it only in the
// host's `events.jsonl` — and the local slash-command reply proves the frame
// below cannot be stood in for a turn: the recorded hint shape
// (`grok-acp-premise-slash-hint-frames.jsonl`: `agent_message_chunk` +
// `turn_completed` + the prompt response with `stopReason: "end_turn"`, elapsed
// 329 ms) carries none of them, and so does every local reply of the read-only
// sessions.
const (
	// MCPInitMethod is the notification that names the session's MCP init as
	// completed — the moment the premise's first prompt waits for (arm (a)).
	MCPInitMethod = "_x.ai/mcp_initialized"

	// TurnBeginMethod and TurnBeginUpdate name the turn-begin witness on the
	// session's `session/update` stream.
	TurnBeginMethod = "session/update"
	TurnBeginUpdate = "session_info_update"
)

// MCPInitFrame reports the MCP-init completion frame (probe P-GK-PREMISE): the
// `_x.ai/mcp_initialized` notification, which names the session, the tool count
// it connected, and the elapsed milliseconds.
//
// A progress frame (`_x.ai/mcp/init_progress`), a per-server status frame, the
// servers_updated frame, and every other frame name no completed init.
func MCPInitFrame(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	return frame.Method == MCPInitMethod && frame.Params.SessionID != ""
}

// TurnBeginFrame reports the turn-begin witness (probe P-GK-PREMISE): the
// `session/update` notification whose update is `session_info_update` — the
// frame the host streams only once a model turn is running.
//
// It is a side-effect frame: the host streams it because a turn derived a title,
// not because the client asked. The probe proved it lands on two fresh-session
// turns (a new `session/new` per turn); whether a resumed or titled session
// re-emits it on its first prompt is UNVERIFIED — no probe ran a resume. A resume
// that streams no witness closes the premise `delivered: false` with the no-turn
// cause at the bound (SPEC-044 ### CDT-884 AC4/AC9), never as a silent success.
//
// A message chunk (a local slash-command reply streams one), a tool frame, the
// extension channel's `turn_completed`, a prompt response with a stopReason, and
// every MCP progress frame name no turn begin.
func TurnBeginFrame(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	return frame.Method == TurnBeginMethod && frame.ID == nil &&
		frame.Params.Update.SessionUpdate == TurnBeginUpdate
}
