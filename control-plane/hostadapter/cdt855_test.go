package hostadapter

import (
	"strings"
	"testing"
)

// SPEC-057 CDT-855-C1 AC3: a JSON-RPC error answer to an armed, known id
// records the stamp and the host's message (string or object form); an error
// answer for an unarmed or unknown id records nothing.
func TestErrorAnswerRecordsOnlyArmedKnownIDs(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)

	// Known but unarmed: records nothing.
	cap.NoteRequestID(5)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":5,"error":{"code":-1,"message":"unarmed"}}`)
	if stamp, errText := cap.SteerAnswer(5); stamp != "" || errText != "" {
		t.Errorf("unarmed error answer recorded (%q, %q), want nothing", stamp, errText)
	}

	// Armed but unknown: records nothing.
	cap.ArmSteerAnswer(9)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":9,"error":"unknown"}`)
	if stamp, errText := cap.SteerAnswer(9); stamp != "" || errText != "" {
		t.Errorf("unknown error answer recorded (%q, %q), want nothing", stamp, errText)
	}

	// Known and armed, object error: message and code carried.
	cap.NoteRequestID(11)
	cap.ArmSteerAnswer(11)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":11,"error":{"code":-32603,"message":"session busy"}}`)
	stamp, errText := cap.SteerAnswer(11)
	if stamp == "" {
		t.Error("armed object error answer recorded no stamp")
	}
	if !strings.Contains(errText, "session busy") || !strings.Contains(errText, "-32603") {
		t.Errorf("object error = %q, want message and code", errText)
	}

	// Known and armed, string error: carried verbatim.
	cap.NoteRequestID(12)
	cap.ArmSteerAnswer(12)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":12,"error":"host said no"}`)
	stamp, errText = cap.SteerAnswer(12)
	if stamp == "" || errText != "host said no" {
		t.Errorf("string error = (%q, %q), want stamp and \"host said no\"", stamp, errText)
	}

	// One answer per armed id: a second answer changes nothing.
	writeLines(t, cap, `{"jsonrpc":"2.0","id":12,"result":{"stopReason":"end_turn"}}`)
	if stamp2, errText2 := cap.SteerAnswer(12); stamp2 != stamp || errText2 != errText {
		t.Errorf("second answer changed the record: (%q, %q) -> (%q, %q)", stamp, errText, stamp2, errText2)
	}
}

// DisarmSteerAnswer ends the watch: a late answer after the pair closed
// records nothing (SPEC-057 CDT-855-C1 AC5).
func TestDisarmedSteerIDIgnoresLateAnswer(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(4)
	cap.ArmSteerAnswer(4)
	cap.DisarmSteerAnswer(4)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	if stamp, errText := cap.SteerAnswer(4); stamp != "" || errText != "" {
		t.Errorf("disarmed id recorded (%q, %q), want nothing", stamp, errText)
	}
}
