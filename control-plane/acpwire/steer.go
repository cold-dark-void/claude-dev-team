package acpwire

import (
	"encoding/json"
	"strings"
)

// CorrectionTag returns the bracketed correction marker carried by a message.
func CorrectionTag(text string) string {
	i := strings.Index(text, "[correction_seq=")
	if i < 0 {
		return ""
	}
	j := strings.Index(text[i:], "]")
	if j < 0 {
		return ""
	}
	return text[i : i+j+1]
}

// DecodeSteerFrame decodes the message carried by a host steer frame and
// separates its correction marker from the operator text.
func DecodeSteerFrame(frame string) (tag, text string, ok bool) {
	text, ok = steerFrameText(frame)
	tag = CorrectionTag(text)
	if tag != "" {
		text = strings.TrimSpace(text[:strings.Index(text, tag)])
	}
	return tag, text, ok
}

// SteerFrameSignature returns the marker and trimmed text used to match an
// echo of a written frame.
func SteerFrameSignature(frame string) (tag, text string) {
	tag, text, _ = DecodeSteerFrame(frame)
	return tag, strings.TrimSpace(text)
}

// steerFrameText decodes ACP prompts, omp steer commands, Claude stream-json
// user messages, JSON strings, and plain text.
func steerFrameText(frame string) (string, bool) {
	trimmed := strings.TrimSpace(frame)
	if trimmed == "" {
		return "", false
	}
	if trimmed[0] != '{' {
		var text string
		if json.Unmarshal([]byte(trimmed), &text) == nil {
			return text, true
		}
		if trimmed[0] != '[' {
			return trimmed, true
		}
		return trimmed, false
	}
	var f struct {
		Method  string          `json:"method"`
		Type    string          `json:"type"`
		Message json.RawMessage `json:"message"`
		Params  struct {
			Message json.RawMessage `json:"message"`
			Prompt  json.RawMessage `json:"prompt"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &f) != nil {
		return trimmed, false
	}
	if len(f.Params.Prompt) > 0 {
		var text string
		if json.Unmarshal(f.Params.Prompt, &text) == nil {
			return text, true
		}
		return ContentText(f.Params.Prompt), true
	}
	if len(f.Params.Message) > 0 {
		var text string
		if json.Unmarshal(f.Params.Message, &text) == nil {
			return text, true
		}
	}
	if f.Method == "session/prompt" {
		return "", false
	}
	if f.Type == "steer" {
		var text string
		if json.Unmarshal(f.Message, &text) == nil {
			return text, true
		}
		return "", true
	}
	if f.Type == "user" {
		var message struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(f.Message, &message) == nil && len(message.Content) > 0 {
			return ContentText(message.Content), true
		}
	}
	return trimmed, false
}
