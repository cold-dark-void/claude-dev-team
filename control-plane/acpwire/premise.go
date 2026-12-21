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

	// UserMessageUpdate names the session's own echo of a prompt on the same
	// `session/update` stream (SPEC-057 ### CDT-888 AC1(a), probe P-GK-ACP-4):
	// the frame the agent streams with the text of the message it took.
	UserMessageUpdate = "user_message_chunk"
)

// IsReplay reports the `session/load` replay marker on a notification frame:
// `params._meta.isReplay: true` (probe P-GK-ACP-4, recorded in
// `hostadapter/testdata/grok-acp-session-load-frames.jsonl`). A resumed session
// streams its whole history under this marker, so a replayed frame names
// nothing that is happening now — it names what already happened.
func IsReplay(line string) bool {
	var frame struct {
		Params struct {
			Meta struct {
				IsReplay bool `json:"isReplay"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &frame) != nil {
		return false
	}
	return frame.Params.Meta.IsReplay
}

// UserMessageEcho decodes the user-message witness (SPEC-057 ### CDT-888
// AC1(a)): the text of a LIVE, non-replayed `session/update`
// `user_message_chunk` — the frame the agent streams with the text of the
// prompt it took, which is the session's own proof that it received a written
// steer frame.
//
// A replayed chunk (IsReplay) answers no echo: the recorded `session/load`
// stream replays the session's premise that way, and the probe that pinned the
// marker is the reason a replayed frame can never close a correction written
// after the resume. An agent-message chunk, a tool frame, the turn-begin frame,
// a prompt response, prose, and a chunk that carries no text answer no echo.
func UserMessageEcho(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return "", false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Params struct {
			Update struct {
				SessionUpdate string          `json:"sessionUpdate"`
				Content       json.RawMessage `json:"content"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return "", false
	}
	if frame.Method != TurnBeginMethod || frame.ID != nil ||
		frame.Params.Update.SessionUpdate != UserMessageUpdate {
		return "", false
	}
	text := ContentText(frame.Params.Update.Content)
	if text == "" || IsReplay(trimmed) {
		return "", false
	}
	return text, true
}

// ContentText reads the text of one ACP content member: a single
// `{"type":"text","text":…}` block, or an array of them joined in order. Any
// other member — an image, a resource, an unreadable block — contributes
// nothing.
func ContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &block) == nil {
		if block.Type == "text" {
			return block.Text
		}
		return ""
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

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
// every MCP progress frame name no turn begin. A REPLAYED `session_info_update`
// names none either (SPEC-057 ### CDT-888 AC1, probe P-GK-ACP-4): a resumed
// session streams its history under `_meta.isReplay: true`, and a replay
// describes a turn that already ran.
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
		frame.Params.Update.SessionUpdate == TurnBeginUpdate && !IsReplay(trimmed)
}
