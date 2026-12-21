package hostadapter

import (
	"encoding/json"
	"testing"
)

// The plane's one content-block decoder (SPEC-044 ### CDT-859 AC3b, the CDT-859
// re-review): the capture's text extraction and the chief's transcript read
// decode the same host content shapes — a plain string, one text block, a list of
// typed blocks — and a non-text block carries no session text.

func TestContentTextBlocksAnswersEveryContentShape(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"the plain string form", `"a turn of text"`, []string{"a turn of text"}},
		{"the string form carries the escaped newlines", `"line one\nline two"`,
			[]string{"line one\nline two"}},
		{"one text block", `{"type":"text","text":"the reply"}`, []string{"the reply"}},
		{"one non-text block carries no text", `{"type":"tool_use","name":"bash"}`, nil},
		{"the block list keeps the text blocks in order",
			`[{"type":"text","text":"one"},{"type":"reasoning","text":"hidden"},{"type":"text","text":"two"}]`,
			[]string{"one", "two"}},
		{"a block list with no text block", `[{"type":"image","source":"png"}]`, []string{}},
		{"an empty content answers nothing", ``, nil},
		{"a null content answers nothing", `null`, nil},
		{"a bare number is no content", `7`, nil},
		{"a truncated record is no content", `{"type":"text",`, nil},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := ContentTextBlocks(json.RawMessage(tc.raw))
			if len(got) != len(tc.want) {
				t.Fatalf("ContentTextBlocks(%s) = %q, want %q", tc.raw, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("ContentTextBlocks(%s) = %q, want %q", tc.raw, got, tc.want)
				}
			}
		})
	}
}

// The capture's own reading is the decoder's blocks joined: the frame chunks are
// tokens of one reply, so the capture concatenates them with nothing between
// (the ACP agent_message_chunk shape, CDT-690).
func TestContentTextJoinsTheDecodedBlocks(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"one text block", `{"type":"text","text":"the reply"}`, "the reply"},
		{"the block list joins with nothing",
			`[{"type":"text","text":"STEP"},{"type":"text","text":"-"},{"type":"text","text":"DONE"}]`,
			"STEP-DONE"},
		{"a non-text block contributes nothing",
			`[{"type":"tool_call","name":"bash"},{"type":"text","text":"after"}]`, "after"},
		{"the plain string form answers the string", `"a whole reply"`, "a whole reply"},
		{"empty content answers no text", ``, ""},
		{"a null content answers no text", `null`, ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if got := contentText(json.RawMessage(tc.raw)); got != tc.want {
				t.Errorf("contentText(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
