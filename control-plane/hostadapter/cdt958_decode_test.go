package hostadapter

import (
	"encoding/json"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// MUST/CDT-958 AC4: the chief and the capture share one decoder for every
// steer frame layout the host adapter writes.
func TestCDT958DecodeSteerFrameMessage(t *testing.T) {
	const message = "apply the queued correction"
	tag := acpwire.CorrectionTag(message + correctionTag(7))
	encoded, err := json.Marshal(message + correctionTag(7))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		frame string
	}{
		{name: "grok prompt", frame: grokPromptFrame("session-1", message+tag, 7)},
		{name: "omp steer", frame: ompSteerFrame("", message+tag, 0)},
		{name: "claude user", frame: streamJSONUserFrame("", message+tag, 0)},
		{name: "json string", frame: string(encoded)},
		{name: "plain text", frame: message + tag},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotTag, gotText, ok := DecodeSteerFrame(tc.frame)
			if !ok || gotTag != tag || gotText != message {
				t.Fatalf("DecodeSteerFrame = (%q, %q, %v), want (%q, %q, true)", gotTag, gotText, ok, tag, message)
			}
		})
	}
	if _, _, ok := DecodeSteerFrame(`{"type":"other","message":"not a correction"}`); ok {
		t.Fatal("an unrelated JSON frame decoded as a correction")
	}
}
