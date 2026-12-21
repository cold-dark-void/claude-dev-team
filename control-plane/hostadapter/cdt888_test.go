package hostadapter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// CDT-888 AC1 (SPEC-057, SPEC-045): the delivery witness of a written steer
// frame. On the ACP transport the session's own stream carries two frames that
// prove it took a prompt — the echoed `user_message_chunk` and the turn-begin
// witness — and a replayed frame of either kind names nothing, because
// `session/load` streams the session's whole history with `_meta.isReplay: true`
// (probe P-GK-ACP-4, the recording
// `testdata/grok-acp-session-load-frames.jsonl`).

// acpUserChunkLine is one `user_message_chunk` notification carrying text;
// replay=true stamps it as a `session/load` replay.
func acpUserChunkLine(t *testing.T, text string, replay bool) string {
	t.Helper()
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	meta := ""
	if replay {
		meta = `"_meta":{"isReplay":true},`
	}
	return `{"jsonrpc":"2.0","method":"session/update","params":{` + meta +
		`"sessionId":"01a2702e-89f2-72a0-aac8-76e9fe74c6f3","update":` +
		`{"sessionUpdate":"user_message_chunk","content":{"type":"text",` +
		`"text":` + string(raw) + `}}}}`
}

// acpTurnBeginLine is one `session_info_update` notification — the turn-begin
// witness — and replay=true stamps it as a replay with the frame's
// `params._meta.isReplay` marker.
func acpTurnBeginLine(replay bool) string {
	meta := ""
	if replay {
		meta = `"_meta":{"isReplay":true},`
	}
	return `{"jsonrpc":"2.0","method":"session/update","params":{` + meta +
		`"sessionId":"01a2702e-89f2-72a0-aac8-76e9fe74c6f3","update":` +
		`{"sessionUpdate":"session_info_update","title":"CDT-888 Steer Witness"}}}`
}

// steerFrameLine is the frame one armed request id names: the Grok prompt
// frame carrying the correction text and its tag.
func steerFrameLine(t *testing.T, requestID int, message string) string {
	t.Helper()
	return grokPromptFrame("01a2702e-89f2-72a0-aac8-76e9fe74c6f3", message, requestID)
}

// AC1(a): the echo decoder names the live, non-replayed `user_message_chunk`
// and its text alone. A replayed chunk, an agent-message chunk, a tool frame,
// the turn-begin frame, a prompt response, and prose name no echo.
func TestTheUserMessageEchoDecoderNamesTheLiveChunkAlone(t *testing.T) {
	echo := "ship it" + correctionTag(7)
	for _, tc := range []struct {
		name, line string
		want       string
	}{
		{"live chunk", acpUserChunkLine(t, echo, false), echo},
		{"replayed chunk", acpUserChunkLine(t, echo, true), ""},
		{"agent chunk", `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s",` +
			`"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text",` +
			`"text":"ship it"}}}}`, ""},
		{"tool frame", toolUpdateFrameLine("tool_call"), ""},
		{"turn begin", acpTurnBeginLine(false), ""},
		{"prompt response", `{"jsonrpc":"2.0","id":2,"result":{"stopReason":"end_turn"}}`, ""},
		{"plain text", "not a frame", ""},
		{"empty", "", ""},
	} {
		got, ok := acpwire.UserMessageEcho(tc.line)
		if tc.want == "" {
			if ok || got != "" {
				t.Errorf("%s: acpwire.UserMessageEcho = (%q, %v), want (\"\", false)",
					tc.name, got, ok)
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("%s: acpwire.UserMessageEcho = (%q, %v), want (%q, true)",
				tc.name, got, ok, tc.want)
		}
	}
}

// AC1(b) and the replay rule: the turn-begin witness refuses a replayed
// `session_info_update` — a resumed session streams its history that way, and no
// replay began a turn.
func TestTheTurnBeginDecoderRefusesAReplayedFrame(t *testing.T) {
	if acpwire.TurnBeginFrame(acpTurnBeginLine(true)) {
		t.Error("a replayed session_info_update named a turn begin")
	}
	if !acpwire.TurnBeginFrame(acpTurnBeginLine(false)) {
		t.Error("the live session_info_update named no turn begin")
	}
}

// AC1(a) on the capture: a live echo that carries the correction's
// `[correction_seq=<seq>]` tag witnesses the armed frame, and the reading
// carries the steer frame's own request id. The first witness wins.
func TestCaptureWitnessesASteerFrameOnTheEchoedCorrectionTag(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	msg := "ship it" + correctionTag(7)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, msg))

	writeLines(t, cap, acpUserChunkLine(t, msg, false))
	at, requestID := cap.SteerWitness(7)
	if at == "" || requestID != 7 {
		t.Fatalf("SteerWitness(7) = (%q, %d), want a stamp and request id 7", at, requestID)
	}
	writeLines(t, cap, acpUserChunkLine(t, msg, false))
	if at2, _ := cap.SteerWitness(7); at2 != at {
		t.Errorf("a later echo moved the witness stamp: %q then %q", at, at2)
	}
}

// AC1(a) on the message text: an echo that carries no tag witnesses the frame
// whose text the session printed.
func TestCaptureWitnessesASteerFrameOnTheEchoedMessageText(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(9)
	cap.ArmSteerAnswer(9)
	cap.ArmSteerWitness(9, steerFrameLine(t, 9, "fold the changelog first"))

	writeLines(t, cap, acpUserChunkLine(t, "fold the changelog first", false))
	if at, id := cap.SteerWitness(9); at == "" || id != 9 {
		t.Errorf("SteerWitness(9) = (%q, %d), want a stamp and request id 9", at, id)
	}
}

// AC1(a) is tag OR text: an echo that prints the correction and drops the tag
// witnesses the tagged frame too. The signature carries both parts for exactly
// this — a session that re-wraps the prompt keeps the words and loses the
// bracketed trailer.
func TestTheMessageTextAloneWitnessesATaggedFrame(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	msg := "ship it" + correctionTag(7)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, msg))

	// The echo carries the correction's text and no marker at all.
	writeLines(t, cap, acpUserChunkLine(t, "ship it", false))
	at, id := cap.SteerWitness(7)
	if at == "" || id != 7 {
		t.Errorf("SteerWitness(7) = (%q, %d), want a stamp and request id 7", at, id)
	}
}

// AC1(a): an echo with no text witnesses nothing — an empty needle would match
// every accumulated echo.
func TestAnEmptyMessageTextWitnessesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	// The frame's text is nothing but the tag trailer.
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, correctionTag(7)))

	writeLines(t, cap, acpUserChunkLine(t, "anything at all", false),
		acpUserChunkLine(t, "", false))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("an untagged empty-text frame witnessed: (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1(a): the echo the pair matches is its own. An echo that landed before the
// arm witnesses nothing for a frame written after it, however exact the text —
// the premise the session echoed at startup is not proof it took a correction
// written a turn later.
func TestAnEchoFromBeforeTheArmWitnessesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	writeLines(t, cap, acpUserChunkLine(t, "ship it"+correctionTag(7), false))

	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "ship it"+correctionTag(7)))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("the pre-arm echo witnessed the frame: (%q, %d), want (\"\", 0)", at, id)
	}

	// The pair's own echo still witnesses it.
	writeLines(t, cap, acpUserChunkLine(t, "ship it"+correctionTag(7), false))
	if at, id := cap.SteerWitness(7); at == "" || id != 7 {
		t.Errorf("the post-arm echo = (%q, %d), want a stamp and request id 7", at, id)
	}
}

// AC1 with the answer channel: the host's refusal is the pair's first terminal
// signal, so it closes the pair and the watch ends with it — the echo that lands
// later names nothing. SteerAnswer keeps both readings and SteerWitness stays
// empty, which is what makes the agent close the pair failed with the host's
// message (SPEC-057 ### CDT-888 AC1, CDT-855-C1 AC3).
func TestAnErrorAnswerBeforeTheWitnessKeepsTheWitnessInert(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	msg := "ship it" + correctionTag(7)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, msg))

	writeLines(t, cap, `{"jsonrpc":"2.0","id":7,"error":{"code":-32603,`+
		`"message":"session busy"}}`)
	at, errText := cap.SteerAnswer(7)
	if at == "" || errText == "" {
		t.Fatalf("SteerAnswer(7) = (%q, %q), want a stamp and the host's message", at, errText)
	}
	if got, id := cap.SteerWitness(7); got != "" || id != 0 {
		t.Fatalf("the pair carries a witness before the echo: (%q, %d)", got, id)
	}

	writeLines(t, cap, acpUserChunkLine(t, msg, false), acpTurnBeginLine(false))
	if got, id := cap.SteerWitness(7); got != "" || id != 0 {
		t.Errorf("the witness after the refusal = (%q, %d), want (\"\", 0) — a late "+
			"witness is inert (SPEC-057 ### CDT-888 AC1)", got, id)
	}
	if at2, err2 := cap.SteerAnswer(7); at2 != at || err2 != errText {
		t.Errorf("the late echo moved the answer: (%q, %q) then (%q, %q)", at, errText, at2, err2)
	}
}

// AC1: a witness the capture recorded first is the pair's terminal signal, and
// the host's refusal that lands after it changes nothing — the stamp survives.
func TestTheWitnessSurvivesALaterErrorAnswer(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	msg := "ship it" + correctionTag(7)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, msg))

	writeLines(t, cap, acpUserChunkLine(t, msg, false))
	at, id := cap.SteerWitness(7)
	if at == "" || id != 7 {
		t.Fatalf("SteerWitness(7) = (%q, %d), want a stamp and request id 7", at, id)
	}

	writeLines(t, cap, `{"jsonrpc":"2.0","id":7,"error":{"code":-32603,`+
		`"message":"session busy"}}`)
	if got, gotID := cap.SteerWitness(7); got != at || gotID != 7 {
		t.Errorf("the refusal moved the witness: (%q, %d), want (%q, 7)", got, gotID, at)
	}
	if ans, errText := cap.SteerAnswer(7); ans == "" || errText == "" {
		t.Errorf("SteerAnswer(7) = (%q, %q), want the refusal's stamp and message",
			ans, errText)
	}
}

// AC1/AC5: the close ends the watch, so a late answer for the closed pair
// records nothing at all — no answer stamp and no witness.
func TestALateAnswerAfterTheCloseChangesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	msg := "ship it" + correctionTag(7)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, msg))
	cap.DisarmSteerAnswer(7)

	writeLines(t, cap, `{"jsonrpc":"2.0","id":7,"error":{"code":-32603,`+
		`"message":"session busy"}}`)
	if at, errText := cap.SteerAnswer(7); at != "" || errText != "" {
		t.Errorf("a late answer after the close = (%q, %q), want (\"\", \"\")", at, errText)
	}
	writeLines(t, cap, acpUserChunkLine(t, msg, false))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("a late echo after the close = (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1 and probe P-GK-ACP-4: a replayed echo never witnesses. The recorded
// `session/load` stream carries the session's premise as a replayed
// `user_message_chunk` — the shape that made the shipped code journal a
// correction the session never took.
func TestAReplayedEchoWitnessesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	msg := "Reply with exactly the word PONG and nothing else."
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, msg))
	for _, l := range fixtureFrames(t, "grok-acp-session-load-frames.jsonl") {
		writeLines(t, cap, l)
	}
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("the recorded replay witnessed the frame: (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1(b): the turn-begin witness stamped after the pair's write witnesses the
// open pair. The leg arms before the write so no echo can be missed, and marks
// the write only when the frame verb returned nil.
func TestCaptureWitnessesASteerFrameOnATurnBeginAfterTheArm(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "ship it"+correctionTag(7)))
	cap.MarkSteerWritten(7)

	writeLines(t, cap, acpTurnBeginLine(false))
	at, id := cap.SteerWitness(7)
	if at == "" || id != 7 {
		t.Errorf("SteerWitness(7) = (%q, %d), want a stamp and request id 7", at, id)
	}
}

// AC1(b): a turn-begin that lands between the arm and the write is no witness —
// that turn is not the one this frame's write caused. The turn that begins after
// the write stamp is.
func TestATurnBeginBetweenTheArmAndTheWriteWitnessesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "ship it"+correctionTag(7)))

	writeLines(t, cap, acpTurnBeginLine(false))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("a turn-begin before the write stamp = (%q, %d), want (\"\", 0)", at, id)
	}

	cap.MarkSteerWritten(7)
	writeLines(t, cap, acpTurnBeginLine(false))
	if at, id := cap.SteerWitness(7); at == "" || id != 7 {
		t.Errorf("the turn-begin after the write stamp = (%q, %d), want a stamp and id 7",
			at, id)
	}
}

// AC1(b): a turn-begin witness that lands before the arm is no witness for a
// correction written after it — the pair's own turn is the one that must begin.
func TestATurnBeginBeforeTheArmWitnessesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	writeLines(t, cap, acpTurnBeginLine(false))

	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "ship it"+correctionTag(7)))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("a witness from before the arm = (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1: the arm clears the witness the same request id carried earlier — request
// ids are reused on this transport.
func TestTheArmClearsThePriorWitness(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "first"))
	writeLines(t, cap, acpUserChunkLine(t, "first", false))
	if at, _ := cap.SteerWitness(7); at == "" {
		t.Fatal("the first frame carried no witness")
	}

	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "second"))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("the prior witness survived the arm: (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1: after the pair closes the watch ends — a late echo and a late turn-begin
// are both inert.
func TestDisarmSteerAnswerMakesALateWitnessInert(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, "ship it"+correctionTag(7)))
	cap.DisarmSteerAnswer(7)

	writeLines(t, cap, acpUserChunkLine(t, "ship it"+correctionTag(7), false),
		acpTurnBeginLine(false))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("a witness after the close = (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1: a host whose spec names no echo decoder keeps its existing closure — the
// reading reports no witness for a frame it can never witness.
func TestAHostThatNamesNoEchoWitnessesNothing(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostClaudeCode)
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, "ship it"+correctionTag(7))
	writeLines(t, cap, acpUserChunkLine(t, "ship it"+correctionTag(7), false))
	if at, id := cap.SteerWitness(7); at != "" || id != 0 {
		t.Errorf("Claude Code witnessed a frame: (%q, %d), want (\"\", 0)", at, id)
	}
}

// AC1 on the recorded live turn (the S29 shape): the premise's echo is a live
// `user_message_chunk`, and it witnesses the frame whose text the session
// printed.
func TestCaptureWitnessesTheRecordedLivePremiseEcho(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	lines := fixtureFrames(t, "grok-acp-long-turn-frames.jsonl")
	echo := strings.TrimSpace(firstUserChunkText(t, lines))
	cap.NoteRequestID(7)
	cap.ArmSteerAnswer(7)
	cap.ArmSteerWitness(7, steerFrameLine(t, 7, echo))

	writeLines(t, cap, lines...)
	if at, id := cap.SteerWitness(7); at == "" || id != 7 {
		t.Errorf("the recorded live echo = (%q, %d), want a stamp and request id 7", at, id)
	}
}

// firstUserChunkText is the text of the recording's first `user_message_chunk`
// — the premise the session echoed.
func firstUserChunkText(t *testing.T, lines []string) string {
	t.Helper()
	for _, l := range lines {
		if text, ok := acpwire.UserMessageEcho(l); ok {
			return text
		}
	}
	t.Fatal("the recording carries no user message echo")
	return ""
}
