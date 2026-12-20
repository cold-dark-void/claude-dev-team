package acpwire

import (
	"encoding/json"
	"strings"
)

// The ask_user_question channel of the ACP transport (SPEC-059 ### CDT-883).
//
// AskMethod is the agent→client extension request the Grok host sends when the
// session calls `ask_user_question`: the question is the client's to answer, and
// the tool call stays open until it does. Probe P-GK-ASK-2 (grok 1.0.116, probed
// 2026-12-19, recorded transcript `hostadapter/testdata/grok-acp-ask-frames.jsonl`)
// names the method with the ACP extension prefix `_`, the params that bind it
// (`sessionId`, `toolCallId`, `questions[].question`,
// `questions[].options[].label`/`.description`, `multiSelect`, `mode`), and the
// request id the answer must echo — the id space of the agent's own requests,
// which starts at 0, the id this client sends its `initialize` with.
//
// AskOutcomeAccepted is the accepted-answer outcome of the client's response
// (`AskUserQuestionExtResponse`): the probe's live vocabulary is
// `accepted|chat_about_this|skip_interview|cancelled`, and `answers` is a map
// keyed by the question's own text. AskResolvedUpdate names the notification the
// host streams when the interaction is resolved — its own witness that it took
// the client's answer.
const (
	AskMethod          = "_x.ai/ask_user_question"
	AskOutcomeAccepted = "accepted"
	AskResolvedUpdate  = "interaction_resolved"

	// askResolvedChannel is the extension notification channel the resolution
	// rides; the probe recorded it beside `pending_interaction`.
	askResolvedChannel = "_x.ai/session_notification"
)

// AskOption is one choice of a parked question, as the host named it. The label
// is what the operator answers with; the description says what picking it means.
type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AskQuestion is one question of a parked ask, with every option the host sent.
// No label is truncated or invented (SPEC-059 MUST).
type AskQuestion struct {
	Question string      `json:"question"`
	Options  []AskOption `json:"options"`
}

// AskRequest is the ask the host asked and this client has not answered: the
// request id its answer must echo, the tool call and session it binds to, and
// the questions to put to the operator.
type AskRequest struct {
	RequestID  int           `json:"request_id"`
	SessionID  string        `json:"session_id,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Questions  []AskQuestion `json:"questions"`
}

// AskRequestFrame decodes the agent→client ask request (probe P-GK-ASK-2): a
// JSON-RPC request carrying AskMethod, an id, and at least one question.
//
// A notification (no id), a response (no method), the `tool_call` frames that
// announce the tool, a permission ask, and any questionless request name no ask.
// An id of 0 is a real ask: the agent's request ids start at 0, so the caller
// keys the open state on a flag, never on the id (SPEC-044 CDT-854 review 2).
func AskRequestFrame(line string) (AskRequest, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return AskRequest{}, false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Params struct {
			SessionID  string `json:"sessionId"`
			ToolCallID string `json:"toolCallId"`
			Questions  []struct {
				Question string `json:"question"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return AskRequest{}, false
	}
	if frame.Method != AskMethod || frame.ID == nil || *frame.ID < 0 {
		return AskRequest{}, false
	}
	ask := AskRequest{RequestID: *frame.ID, SessionID: frame.Params.SessionID,
		ToolCallID: frame.Params.ToolCallID}
	for _, q := range frame.Params.Questions {
		if strings.TrimSpace(q.Question) == "" {
			continue
		}
		entry := AskQuestion{Question: q.Question}
		for _, o := range q.Options {
			if strings.TrimSpace(o.Label) == "" {
				continue
			}
			entry.Options = append(entry.Options,
				AskOption{Label: o.Label, Description: o.Description})
		}
		ask.Questions = append(ask.Questions, entry)
	}
	if len(ask.Questions) == 0 {
		return AskRequest{}, false
	}
	return ask, true
}

// AskResolvedToolCallID decodes the host's witness that an interaction it asked
// for is resolved (probe P-GK-ASK-2): the tool call it names. The caller matches
// it against the open ask's own tool call — the frame names the ask it closed,
// and the same tool call can carry a permission interaction beside the question.
func AskResolvedToolCallID(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return "", false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
				ToolCallID    string `json:"tool_call_id"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return "", false
	}
	if frame.Method != askResolvedChannel || frame.ID != nil ||
		frame.Params.Update.SessionUpdate != AskResolvedUpdate ||
		frame.Params.Update.ToolCallID == "" {
		return "", false
	}
	return frame.Params.Update.ToolCallID, true
}

// AskHaltDetail is the run_halted detail of a parked ask (SPEC-059 ### CDT-883
// AC1): the row carries the question itself — every question's text, each
// option's label and description, and the tool-call/request binding the answer
// must echo — so the Needs-you read words the operator's card off the journal row
// alone, across a chiefd restart included.
//
// It is a codec, not a transcript: one ask per row, no host frame is stored.
type AskHaltDetail struct {
	Ask AskRequest `json:"ask"`
}

// EncodeAskHaltDetail renders the halt detail of one parked ask.
func EncodeAskHaltDetail(ask AskRequest) (string, error) {
	raw, err := json.Marshal(AskHaltDetail{Ask: ask})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// DecodeAskHaltDetail reads the ask a halt detail carries, and ok=false for a
// detail that names none — a workflow-halt sentence, a bare reason, and a detail
// whose ask carries no question are all "not an ask row".
func DecodeAskHaltDetail(detail string) (AskRequest, bool) {
	trimmed := strings.TrimSpace(detail)
	if trimmed == "" || trimmed[0] != '{' {
		return AskRequest{}, false
	}
	var p AskHaltDetail
	if json.Unmarshal([]byte(trimmed), &p) != nil || len(p.Ask.Questions) == 0 {
		return AskRequest{}, false
	}
	return p.Ask, true
}
