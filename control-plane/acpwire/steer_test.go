package acpwire

import (
	"strconv"
	"testing"
)

// MUST/CDT-963 AC5: both the adapter and the agent decode every supported
// correction frame through this one wire reader.
func TestCDT963DecodeSteerFrameSharedLayouts(t *testing.T) {
	const message = "apply the queued correction"
	const tag = "[correction_seq=7]"
	text := message + " " + tag
	frames := []string{
		`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"prompt":` + strconv.Quote(text) + `}}`,
		`{"type":"steer","message":` + strconv.Quote(text) + `}`,
		`{"type":"user","message":{"content":[{"type":"text","text":` + strconv.Quote(text) + `}]}}`,
		strconv.Quote(text),
		text,
	}
	for _, frame := range frames {
		gotTag, gotText, ok := DecodeSteerFrame(frame)
		if !ok || gotTag != tag || gotText != message {
			t.Errorf("DecodeSteerFrame(%q) = (%q, %q, %v), want (%q, %q, true)", frame, gotTag, gotText, ok, tag, message)
		}
	}
}
