package hostadapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// CDT-883 (SPEC-059): the Grok `ask_user_question` pair, pinned to the probe
// P-GK-ASK-2 recording. Every assertion here is read off that recording — the
// decoder's request frame, the writer's response frame, and the witness the
// host streams when it takes the answer — never off a guessed serialization
// (SCOPE-Q-2).

const askFramesFile = "grok-acp-ask-frames.jsonl"

// askRecordingFrames is the pinned probe transcript, one frame per line.
func askRecordingFrames(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", askFramesFile))
	if err != nil {
		t.Fatalf("read the pinned ask recording: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		t.Fatal("the pinned ask recording is empty")
	}
	return lines
}

// askFrameAt reads one recording line as a frame.
func askFrameAt(t *testing.T, lines []string, i int) map[string]json.RawMessage {
	t.Helper()
	var f map[string]json.RawMessage
	if err := json.Unmarshal([]byte(lines[i]), &f); err != nil {
		t.Fatalf("frame %d is not JSON: %v", i, err)
	}
	return f
}

// askRequestAt decodes the n-th `_x.ai/ask_user_question` request of the
// recording through the Grok spec's own decoder.
func askRequestAt(t *testing.T, lines []string, n int) (acpwire.AskRequest, string) {
	t.Helper()
	sp := specs[HostGrok]
	if sp.AskRequestFromLine == nil {
		t.Fatal("the Grok spec names no ask-request decoder: an ask_user_question " +
			"call on this transport is a frame nothing reads")
	}
	seen := 0
	for i, l := range lines {
		ask, ok := sp.AskRequestFromLine(l)
		if !ok {
			continue
		}
		if seen == n {
			return ask, lines[i]
		}
		seen++
	}
	t.Fatalf("the recording carries %d ask requests, want at least %d", seen, n+1)
	return acpwire.AskRequest{}, ""
}

// AC1/AC5: the decoder reads the pinned ask request — its request id, the tool
// call it belongs to, the session it names, and every question's text with each
// option's label and description.
func TestTheAskDecoderReadsThePinnedRequestFrame(t *testing.T) {
	lines := askRecordingFrames(t)
	ask, raw := askRequestAt(t, lines, 0)

	var frame struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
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
	if err := json.Unmarshal([]byte(raw), &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Method != acpwire.AskMethod {
		t.Fatalf("the recording's ask method is %q, want %q", frame.Method, acpwire.AskMethod)
	}
	if ask.RequestID != frame.ID {
		t.Errorf("request id = %d, want the recording's %d", ask.RequestID, frame.ID)
	}
	if ask.SessionID != frame.Params.SessionID {
		t.Errorf("session id = %q, want the recording's %q", ask.SessionID, frame.Params.SessionID)
	}
	if ask.ToolCallID != frame.Params.ToolCallID {
		t.Errorf("tool call id = %q, want the recording's %q", ask.ToolCallID, frame.Params.ToolCallID)
	}
	wantQ := frame.Params.Questions
	if len(ask.Questions) != len(wantQ) {
		t.Fatalf("the decoder read %d questions, want %d", len(ask.Questions), len(wantQ))
	}
	for qi, q := range wantQ {
		got := ask.Questions[qi]
		if got.Question != q.Question {
			t.Errorf("question %d text = %q, want %q", qi, got.Question, q.Question)
		}
		if len(got.Options) != len(q.Options) {
			t.Fatalf("question %d carries %d options, want %d", qi, len(got.Options), len(q.Options))
		}
		for oi, o := range q.Options {
			// No option label is truncated or invented (MUST): the operator
			// answers what the recording carries.
			if got.Options[oi].Label != o.Label {
				t.Errorf("question %d option %d label = %q, want %q",
					qi, oi, got.Options[oi].Label, o.Label)
			}
			if got.Options[oi].Description != o.Description {
				t.Errorf("question %d option %d description = %q, want %q",
					qi, oi, got.Options[oi].Description, o.Description)
			}
		}
	}
}

// The decoder reads the ask request and nothing else: a tool_call frame naming
// the ask tool, a permission ask, a notification, and a response name no ask.
func TestTheAskDecoderReadsNoOtherFrame(t *testing.T) {
	lines := askRecordingFrames(t)
	sp := specs[HostGrok]
	if sp.AskRequestFromLine == nil {
		t.Fatal("the Grok spec names no ask-request decoder")
	}
	for i, l := range lines {
		ask, ok := sp.AskRequestFromLine(l)
		if !ok {
			continue
		}
		var frame struct {
			Method string          `json:"method"`
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal([]byte(l), &frame); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if frame.Method != acpwire.AskMethod || frame.ID == nil {
			t.Errorf("frame %d (%s) decoded as an ask request; only the %s "+
				"request with an id is one", i, frame.Method, acpwire.AskMethod)
		}
		if ask.SessionID == "" || ask.ToolCallID == "" {
			t.Errorf("frame %d decoded an ask with no session/tool-call binding: %+v", i, ask)
		}
	}
	// The client's own frames name no ask: the writer's response answers a
	// request, it is never a new one.
	for _, f := range []string{
		`{"jsonrpc":"2.0","id":0,"result":{"outcome":"accepted","answers":{"q":"Red"}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"update":` +
			`{"sessionUpdate":"tool_call","title":"ask_user_question","rawInput":{}}}}`,
		`{"jsonrpc":"2.0","method":"session/request_permission","id":3,"params":{}}`,
		`not json`,
	} {
		if _, ok := sp.AskRequestFromLine(f); ok {
			t.Errorf("decoded an ask request from %s", f)
		}
	}
}

// AC2: the writer's frame is the pinned accepted-answer response — the response
// to the ask's own request id, carrying the `accepted` outcome and the
// operator's answer keyed by the question text. The label probe pins the answer
// that repeats an option label; the typed probe pins free text.
func TestTheAskAnswerFrameIsThePinnedAcceptedResponse(t *testing.T) {
	lines := askRecordingFrames(t)
	sp := specs[HostGrok]
	if sp.AskAnswerFrame == nil {
		t.Fatal("the Grok spec names no ask-answer writer: the operator's answer " +
			"has no frame to travel on")
	}
	cases := []struct {
		n      int
		answer string
	}{
		{0, "Red"},                 // the pinned option label
		{1, "the warm color, Red"}, // the pinned typed text
	}
	for _, tc := range cases {
		ask, raw := askRequestAt(t, lines, tc.n)
		want := askPinnedResponse(t, lines, raw)
		got, ok := sp.AskAnswerFrame(ask, tc.answer)
		if !ok {
			t.Fatalf("AskAnswerFrame(%q) refused: the pinned pair names this shape", tc.answer)
		}
		if got != want {
			t.Errorf("answer %q\n got %s\nwant %s", tc.answer, got, want)
		}
	}
}

// askPinnedResponse is the response frame the recording carries right after the
// ask request line `askRaw`, in the recording's own bytes.
func askPinnedResponse(t *testing.T, lines []string, askRaw string) string {
	t.Helper()
	for i, l := range lines {
		if l != askRaw {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			var f struct {
				Method string          `json:"method"`
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
			}
			if json.Unmarshal([]byte(lines[j]), &f) != nil {
				continue
			}
			if f.Method == "" && f.ID != nil && len(f.Result) > 0 {
				return lines[j]
			}
		}
	}
	t.Fatal("the recording carries no response after the ask request")
	return ""
}

// AC3: no operator answer, no frame. The writer never picks an option, never
// sends a default or accepted frame, and never answers the ask itself.
func TestTheAskAnswerFrameRefusesWithoutAnOperatorAnswer(t *testing.T) {
	lines := askRecordingFrames(t)
	sp := specs[HostGrok]
	ask, _ := askRequestAt(t, lines, 0)
	for _, answer := range []string{"", "   ", "\n"} {
		if frame, ok := sp.AskAnswerFrame(ask, answer); ok {
			t.Errorf("AskAnswerFrame(%q) wrote %s: the run never answers its own ask",
				answer, frame)
		}
	}
	// An ask with no question has nothing to answer and nothing to key on.
	if frame, ok := sp.AskAnswerFrame(acpwire.AskRequest{RequestID: 7}, "Red"); ok {
		t.Errorf("AskAnswerFrame on a questionless ask wrote %s", frame)
	}
	// No other host answers an ask: it asks no question on its transport.
	for _, h := range []Host{HostClaudeCode, HostOmp, HostMiniSwe} {
		if specs[h].AskRequestFromLine != nil || specs[h].AskAnswerFrame != nil {
			t.Errorf("%s names an ask decoder/writer: its host streams no ask", h)
		}
	}
}

// AC1/AC4: the capture holds the pinned ask as one open request, and the
// transport's turn-cancel leg stays shut while the ask is open — the parked ask
// is never cancelled out from under the operator (no `mid_turn_abort`).
func TestTheCaptureHoldsThePinnedAskAndKeepsTheTurnOpen(t *testing.T) {
	lines := askRecordingFrames(t)
	c := NewCapture(HostGrok)
	for _, l := range lines[:10] { // through the ask request
		_, err := c.Write(append([]byte(l), '\n'))
		if err != nil {
			t.Fatal(err)
		}
	}
	ask, ok := c.CapturedAsk()
	if !ok {
		t.Fatal("the capture reports no open ask: the parked question is invisible")
	}
	if ask.ToolCallID == "" || ask.SessionID == "" {
		t.Fatalf("the open ask carries no binding: %+v", ask)
	}
	if len(ask.Questions) == 0 || ask.Questions[0].Question == "" {
		t.Fatalf("the open ask carries no question: %+v", ask)
	}
	// The tool_call frames opened a boundary; the cancel leg refuses while the
	// ask is open (SPEC-059 AC1/AC4).
	if frame, wants := c.CapturedToolStop(""); wants {
		t.Errorf("the capture handed a turn-cancel frame while the ask is open: %s", frame)
	}
}

// AC2: the host's own witness that it took the answer — the
// `interaction_resolved` notification naming the ask's tool call — closes the
// open ask and stamps the request id, the reading the correction pair closes
// `injected` on. An un-armed write records nothing (SPEC-044 CDT-828 AC2).
func TestTheAskResolvedWitnessClosesTheAskAndStampsTheAnswer(t *testing.T) {
	lines := askRecordingFrames(t)
	c := NewCapture(HostGrok)
	for _, l := range lines[:11] { // through the client's answer frame
		if _, err := c.Write(append([]byte(l), '\n')); err != nil {
			t.Fatal(err)
		}
	}
	ask, ok := c.CapturedAsk()
	if !ok {
		t.Fatal("the capture reports no open ask after the answer frame")
	}
	// The answer frame the recording carries answers the ask's own request id;
	// the writer arms it as it writes (SPEC-044 CDT-828 AC2).
	c.NoteRequestID(ask.RequestID)
	c.ArmSteerAnswer(ask.RequestID)
	if _, resolved := c.SteerAnswer(ask.RequestID); resolved != "" {
		t.Fatal("the answer is stamped before the host's witness landed")
	}
	if _, err := c.Write(append([]byte(lines[11]), '\n')); err != nil { // interaction_resolved
		t.Fatal(err)
	}
	at, errText := c.SteerAnswer(ask.RequestID)
	if at == "" {
		t.Fatal("the interaction_resolved witness stamped nothing: the correction " +
			"pair would stay queued with the turn consumed")
	}
	if errText != "" {
		t.Fatalf("the witness read a refusal: %q", errText)
	}
	if _, ok := c.CapturedAsk(); ok {
		t.Error("the ask stayed open after the host resolved it")
	}
	// The turn-cancel leg re-opens: the ask is answered, so a later halt stops
	// the work that follows it (CDT-854's seam is unchanged).
	c.NoteToolStopSent()
	if frame, wants := c.CapturedToolStop(""); wants {
		t.Errorf("CapturedToolStop answered %s with no boundary pending", frame)
	}
}

// An un-armed witness records nothing: the ask's request id is the agent's own
// id space (the probe's request lands on id 0, the same id this client sends
// `initialize` with), so only an armed id is a witness (CDT-854 review 2).
func TestTheAskResolvedWitnessNeedsTheArmedRequestID(t *testing.T) {
	lines := askRecordingFrames(t)
	c := NewCapture(HostGrok)
	for _, l := range lines[:12] { // through the resolved witness
		if _, err := c.Write(append([]byte(l), '\n')); err != nil {
			t.Fatal(err)
		}
	}
	ask, ok := c.CapturedAsk()
	if !ok {
		t.Fatal("the capture reports no open ask")
	}
	if _, errText := c.SteerAnswer(ask.RequestID); errText != "" {
		t.Fatalf("an un-armed witness recorded a refusal: %q", errText)
	}
}

// askSteerSeam is the node-agent seam of a run parked on a question: it records
// the message and the frame the adapter rendered and touches no process.
type askSteerSeam struct {
	mu      sync.Mutex
	calls   int
	message string
	frame   string
}

func (s *askSteerSeam) Supervise(context.Context, *journal.Engine, agent.StartRequest,
	io.Writer) error {
	return nil
}

func (s *askSteerSeam) Stop(context.Context, *journal.Engine, string, time.Duration) error {
	return nil
}

func (s *askSteerSeam) Status(context.Context, *journal.Engine, string) (agent.StatusReport, error) {
	return agent.StatusReport{}, nil
}

func (s *askSteerSeam) Steer(_ context.Context, _ *journal.Engine, _, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.message = message
	s.frame = message
	return nil
}

func (s *askSteerSeam) SteerFrame(_ context.Context, _ *journal.Engine, _, message string,
	render func(intentSeq int64) string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.message = message
	s.frame = render(1)
	return nil
}

func (s *askSteerSeam) reading() (int, string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.message, s.frame
}

// askSteerAdapter is an adapter over a run whose capture holds the pinned ask.
func askSteerAdapter(t *testing.T, lines []string, seam *askSteerSeam) *Adapter {
	t.Helper()
	c := NewCapture(HostGrok)
	for _, l := range lines[:10] { // through the ask request
		if _, err := c.Write(append([]byte(l), '\n')); err != nil {
			t.Fatal(err)
		}
	}
	return &Adapter{Agent: seam, runs: map[string]*runRecord{
		"run-ask": {Host: HostGrok, Cap: c},
	}, seqs: map[string]int{}}
}

// AC2: the correction handed to a run parked on a question is written as the
// answer to the ask's own request id on the SAME session — the pinned response
// frame, with the operator's ruling as the tool result of the call that asked.
// It is never the host's steer frame: a `session/prompt` is a new turn. The
// intent row keeps the operator's text, so the corrections surface reads the
// ruling, never its wire frame, and no correction link rides the ask (the ask's
// request id is the host's own).
func TestTheSteerOfAParkedAskIsTheAnswerFrameOnItsOwnRequestID(t *testing.T) {
	lines := askRecordingFrames(t)
	ask, askRaw := askRequestAt(t, lines, 0)
	want := askPinnedResponse(t, lines, askRaw)

	seam := &askSteerSeam{}
	a := askSteerAdapter(t, lines, seam)
	if err := a.Steer(context.Background(), newEngine(t), SteerRequest{
		RunID: "run-ask", Host: HostGrok, SessionID: ask.SessionID, Message: "Red",
	}); err != nil {
		t.Fatalf("steer of a parked ask: %v", err)
	}
	calls, msg, frame := seam.reading()
	if calls != 1 {
		t.Fatalf("the adapter handed over %d frames, want one", calls)
	}
	if frame != want {
		t.Errorf("delivered frame\n got %s\nwant the pinned response %s", frame, want)
	}
	if msg != "Red" {
		t.Errorf("the pair's message = %q, want the operator's ruling", msg)
	}
	if strings.Contains(frame, "session/prompt") {
		t.Errorf("the answer rode a new turn instead of the tool result: %s", frame)
	}
	if strings.Contains(frame, "correction_seq") {
		t.Errorf("the ask answer carries a correction link, which the ask request "+
			"names no seq for: %s", frame)
	}

	// AC3: a ruling with no text refuses, and nothing is handed over — the run
	// never answers its own ask with a default option.
	quiet := &askSteerSeam{}
	b := askSteerAdapter(t, lines, quiet)
	err := b.Steer(context.Background(), newEngine(t), SteerRequest{
		RunID: "run-ask", Host: HostGrok, SessionID: ask.SessionID, Message: "   ",
	})
	if !errors.Is(err, journal.ErrInvalid) {
		t.Errorf("a blank answer to a parked ask = %v, want %v", err, journal.ErrInvalid)
	}
	if calls, _, frame := quiet.reading(); calls != 0 {
		t.Errorf("a blank answer handed over %d frames (%s), want none", calls, frame)
	}
}
