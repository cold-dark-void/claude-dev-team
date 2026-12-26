package hostadapter

import "testing"

// MUST/CDT-885 AC2/AC6: only a completed turn arms the additive correction
// gate. A cancelled turn keeps the legacy idle reading without opening that
// gate, and a real turn-begin closes a completed-turn reading.
func TestCDT885CompletedTurnGateRequiresCompletedTurnEnd(t *testing.T) {
	captureLogTo(t)
	cancelled := []string{
		`{"jsonrpc":"2.0","id":2,"result":{"stopReason":"cancelled"}}`,
		`{"jsonrpc":"2.0","method":"_x.ai/session/update","params":{"sessionId":"s","update":{"sessionUpdate":"turn_completed","stop_reason":"cancelled"}}}`,
	}
	for _, line := range cancelled {
		cap := NewCapture(HostGrok)
		writeLines(t, cap, line)
		if idle, named := cap.Idle(); !idle || !named {
			t.Fatalf("legacy idle after cancelled turn = (%v, %v), want (true, true): %s", idle, named, line)
		}
		if completed, named := cap.CompletedTurnIdle(); !named || completed {
			t.Fatalf("completed-turn reading after cancelled turn = (%v, %v), want (false, true): %s", completed, named, line)
		}
	}

	cap := NewCapture(HostGrok)
	writeLines(t, cap, `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	if completed, named := cap.CompletedTurnIdle(); !completed || !named {
		t.Fatalf("completed-turn reading after end_turn = (%v, %v), want (true, true)", completed, named)
	}
	cap.NoteRequestID(4)
	if completed, _ := cap.CompletedTurnIdle(); !completed {
		t.Fatal("a client request-id write erased the completed-turn reading")
	}
	writeLines(t, cap, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"session_info_update"}}}`)
	if completed, _ := cap.CompletedTurnIdle(); completed {
		t.Fatal("a new turn-begin left the completed-turn reading armed")
	}
}

// MUST/CDT-885 AC6: an open permission or operator question is not a completed
// idle turn. The additive reading must not disarm the existing ask park.
func TestCDT885LegacyIdleSeedsDoNotProveCompletedTurn(t *testing.T) {
	captureLogTo(t)
	for _, seed := range []func(*Capture, bool){
		func(c *Capture, idle bool) { c.NoteIdle(idle) },
		func(c *Capture, idle bool) { c.NoteIdleSeed(idle) },
	} {
		cap := NewCapture(HostGrok)
		seed(cap, true)
		if idle, named := cap.Idle(); !idle || !named {
			t.Fatalf("legacy idle seed = (%v, %v), want (true, true)", idle, named)
		}
		if completed, named := cap.CompletedTurnIdle(); !named || completed {
			t.Fatalf("generic idle seed proved a completed turn = (%v, %v)", completed, named)
		}
	}
}

func TestCDT885OpenAskClosesCompletedTurnIdle(t *testing.T) {
	captureLogTo(t)
	var askLine string
	for _, line := range askRecordingFrames(t) {
		if _, ok := specs[HostGrok].AskRequestFromLine(line); ok {
			askLine = line
			break
		}
	}
	if askLine == "" {
		t.Fatal("the ask recording carries no ask request")
	}
	frames := map[string]string{
		"permission":   `{"jsonrpc":"2.0","method":"session/request_permission","id":3,"params":{"toolCall":{"toolCallId":"c","title":"inspect"}}}`,
		"operator_ask": askLine,
	}
	for name, line := range frames {
		t.Run(name, func(t *testing.T) {
			cap := NewCapture(HostGrok)
			writeLines(t, cap,
				`{"jsonrpc":"2.0","id":2,"result":{"stopReason":"end_turn"}}`, line)
			if completed, _ := cap.CompletedTurnIdle(); completed {
				t.Fatal("an open ask left the completed-turn correction gate armed")
			}
		})
	}
}
